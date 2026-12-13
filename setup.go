package opnborg

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/joho/godotenv"
)

// env var prefix constants used by checkSetRequiredOPN to walk OPN_TARGETS_*
// group definitions out of the process environment.
const (
	_opnTargetsPrefix     = "OPN_TARGETS_"
	_opnTargetsDescPrefix = "OPN_TARGETS_DESC_"
	_opnTargetsImgPrefix  = "OPN_TARGETS_IMGURL_"
)

// global
var (
	hive                                   []string
	hiveMutex, unifiMutex, unifiWatchMutex sync.Mutex
	updateOPN                              = make(chan bool, 1)
	updateUnifiBackup                      = make(chan bool, 1)
	updateUnifiExport                      = make(chan bool, 1)
	updateUnifiWatch                       = make(chan bool, 1)
	unifiStatus                            string
	unifiWatchStatus                       string
)

// Setup reads OPNBorgs configuration via env, sanitizes, sets sane defaults
func Setup() (*OPNCall, error) {
	// load .env
	_ = godotenv.Load()

	// var
	var err error

	// setup from env
	config := &OPNCall{
		Key:       os.Getenv("OPN_APIKEY"),
		Secret:    os.Getenv("OPN_APISECRET"),
		TLSKeyPin: os.Getenv("OPN_TLSKEYPIN"),
		Path:      os.Getenv("OPN_PATH"),
		Email:     os.Getenv("OPN_EMAIL"),
	}

	// check if we meet basic opnsense requirements
	config.Enable = checkSetRequiredOPN()
	config.Targets = os.Getenv("OPN_TARGETS")

	// check if we meet basic unifi web-fetch backup requirements
	config.Unifi.Backup.Enable = checkSetRequiredUnifi()

	// unifi autoBackup folder watch & sync
	//
	// When OPN_UNIFI_WATCH_PATH points at the Unifi controller autoBackup
	// directory (e.g. /var/lib/unifi/data/backup/autobackup) the daemon arms a
	// goroutine that watches for filesystem change events (add/delete/rename)
	// and mirrors the newest .unf backup into the local store. The watcher is
	// only enabled when the directory exists AND contains a readable
	// autobackup_meta.json marker file (existence + read access is enough; its
	// contents are not parsed or validated); otherwise the feature is silently
	// disabled so opnborg keeps running on hosts that do not host a co-located
	// controller.
	//
	// This block runs BEFORE the minimum-requirements gate so a watch-only
	// deployment (no OPN_TARGETS, no OPN_UNIFI_WEBUI fetcher) is a valid
	// configuration: the file watcher is the sole source of backups.
	unifiWatchEnable.Store(false)
	config.Unifi.Watch.Enable = false
	config.Unifi.Watch.SetupErr = ""
	if isEnv("OPN_UNIFI_WATCH_PATH") {
		watchPath := os.Getenv("OPN_UNIFI_WATCH_PATH")
		info, err := os.Stat(watchPath)
		if err != nil {
			config.Unifi.Watch.SetupErr = "SOURCE-FOLDER-NOT-FOUND: " + err.Error()
			displayChan <- []byte("[UNIFI][WATCH][DISABLED][" + config.Unifi.Watch.SetupErr + "] " + watchPath)
		} else if !info.IsDir() {
			config.Unifi.Watch.SetupErr = "SOURCE-FOLDER-NOT-A-DIRECTORY: " + watchPath
			displayChan <- []byte("[UNIFI][WATCH][DISABLED][" + config.Unifi.Watch.SetupErr + "]")
		} else {
			metaPath := filepath.Join(watchPath, "autobackup_meta.json")
			// the marker file only needs to exist and be readable; its contents
			// are not parsed or validated, so a controller-emitted marker that
			// is not well-formed XML no longer blocks the watcher.
			if _, err := os.ReadFile(metaPath); err != nil {
				config.Unifi.Watch.SetupErr = "META-FILE-NOT-READABLE: " + err.Error()
				displayChan <- []byte("[UNIFI][WATCH][DISABLED][" + config.Unifi.Watch.SetupErr + "] " + metaPath)
			} else {
				config.Unifi.Watch.Enable = true
				// the watcher outlives the startup directory: startWeb chdirs
				// into the store, so a relative source path is anchored here
				if abs, absErr := filepath.Abs(watchPath); absErr == nil {
					watchPath = abs
					metaPath = filepath.Join(watchPath, "autobackup_meta.json")
				}
				config.Unifi.Watch.Path = watchPath
				config.Unifi.Watch.Meta = metaPath
				if fi, err := os.Stat(metaPath); err == nil {
					config.Unifi.Watch.LastTS = fi.ModTime()
				}
				unifiWatchEnable.Store(true)
				unifiWatchPath = watchPath
				displayChan <- []byte("[UNIFI][WATCH][ENABLED][SOURCE] " + watchPath)
			}
		}
	}

	// check if we meet basic requirements: at least one backup source (OPN
	// hive, Unifi web-fetch backup, or Unifi autoBackup folder watch) must be
	// enabled, otherwise opnborg has nothing to do.
	if !config.Enable && !config.Unifi.Backup.Enable && !config.Unifi.Watch.Enable {
		return nil, errors.New("please enable either OPN or Unifi backup, Please set OPN_TARGETS and OPN_APIKEY & OPN_APISECRET or OPN_UNIFI_WEBUI and OPN_UNIFI_BACKUP_USER & SECRET, or point OPN_UNIFI_WATCH_PATH at a co-located Unifi autoBackup folder")
	}

	// setup app name
	if config.AppName == "" {
		config.AppName = "[OPNBORG-API]"
	}

	// sanitize input. The store path is resolved to an absolute path so the
	// various os.Chdir call sites (gitInit / gitCheckIn / startWeb) always
	// land on the same directory: with a relative OPN_PATH a first Chdir
	// would move the process working directory and a second relative Chdir
	// would resolve against the new base, escaping the store.
	if config.Path == "" {
		config.Path = "."
	}
	if abs, absErr := filepath.Abs(config.Path); absErr == nil {
		config.Path = abs
	}

	// validate bools
	config.Daemon = !isEnv("OPN_NODAEMON")
	config.Debug = isEnv("OPN_DEBUG")

	// TLS version range for OPNsense API fetches (default: TLS 1.3 only).
	// Lowering OPN_TLS_MAX_VERSION to 1.2 is the compatibility escape hatch
	// for appliances whose FreeBSD kTLS record stream corrupts TLS 1.3
	// response bodies (truncated backup XML, "unsolicited response" tails:
	// a fresh connection per fetch attempt plus the retry in fetchXML repair
	// transient splits; a TLS 1.2 negotiation avoids the TLS 1.3 record path
	// entirely for persistent offenders).
	config.TLSMin, config.TLSMax = tls.VersionTLS13, tls.VersionTLS13
	for _, knob := range []struct {
		env string
		dst *uint16
	}{
		{"OPN_TLS_MIN_VERSION", &config.TLSMin},
		{"OPN_TLS_MAX_VERSION", &config.TLSMax},
	} {
		if val := strings.TrimSpace(os.Getenv(knob.env)); val != "" {
			ver, verErr := parseTLSVersion(knob.env, val)
			if verErr != nil {
				return nil, verErr
			}
			*knob.dst = ver
		}
	}
	if config.TLSMin > config.TLSMax {
		return nil, errors.New("[SETUP][OPN_TLS_MIN_VERSION] must not exceed OPN_TLS_MAX_VERSION (" + tlsVersionString(config.TLSMin) + " > " + tlsVersionString(config.TLSMax) + ")")
	}

	// configure WebUI authentication credentials (OPN_AUTH_HASH /
	// OPN_AUTH_SALT). When both are set with valid-looking values the
	// [ Authenticate ] button in the nav bar unlocks admin mode per browser
	// session; otherwise the WebUI stays in monitoring-only mode.
	authInit()

	// configure backup storage git repo management (init + auto commit +
	// optional upstream SSH sync). The feature is opt-in via OPN_GIT_ENABLE;
	// when disabled the storage folder is left as a plain directory tree.
	config.Git.Enable = isEnv("OPN_GIT_ENABLE")
	config.Git.Upstream = os.Getenv("OPN_GIT_UPSTREAM")
	config.Git.SSHKey = os.Getenv("OPN_GIT_SSH_KEY")
	// Resolve a relative SSH key path against the startup working directory
	// once, up front: gitInit/gitCheckIn chdir the process into config.Path
	// and never restore it, so a relative OPN_GIT_SSH_KEY that validates at
	// startup would later be resolved against the store root and every
	// upstream push would fail with "no such file".
	if config.Git.SSHKey != "" {
		if abs, absErr := filepath.Abs(config.Git.SSHKey); absErr == nil {
			config.Git.SSHKey = abs
		}
	}
	config.Git.SSHHostKey = os.Getenv("OPN_GIT_SSH_HOSTKEY")
	if err := validateGitConfig(config); err != nil {
		return nil, err
	}

	// configure Ollama-assisted commit message generation. When both a REST
	// API base URL and a model name are set, every non-Unifi backup diff is
	// routed to the model so it can author a short headline plus an extensive
	// explanation in the context of an OPNsense XML firewall configuration.
	// Unifi .unf backup check-ins are always committed with the default
	// message without consulting the model.
	config.Ollama.URL = strings.TrimSpace(os.Getenv("OLLAMA_DESC_URL"))
	config.Ollama.Model = strings.TrimSpace(os.Getenv("OLLAMA_DESC_MODEL"))
	config.Ollama.Enable = config.Ollama.URL != "" && config.Ollama.Model != ""
	if config.Ollama.Enable {
		if _, err := url.Parse(config.Ollama.URL); err != nil {
			return nil, fmt.Errorf("env variable 'OLLAMA_DESC_URL' parse error: %w", err)
		}
	}

	// configure OpenAI-compatible commit message generation as a fallback
	// when Ollama is not configured (no OLLAMA_DESC_URL / OLLAMA_DESC_MODEL)
	// or the Ollama endpoint is unreachable. The OpenAI-compatible REST API
	// uses the /chat/completions endpoint with a messages array and an
	// optional bearer token. The model is optional and defaults to
	// _openaiDefaultModel when empty; the token is optional (some
	// OpenAI-compatible servers, e.g. a local vLLM/Ollama /v1 shim, do not
	// require authentication); the URL is required for the feature to arm.
	config.OpenAI.URL = strings.TrimSpace(os.Getenv("OPENAPI_DESC_URL"))
	config.OpenAI.Model = strings.TrimSpace(os.Getenv("OPENAPI_DESC_MODEL"))
	config.OpenAI.Token = strings.TrimSpace(os.Getenv("OPENAPI_DESC_TOKEN"))
	config.OpenAI.Enable = config.OpenAI.URL != ""
	if config.OpenAI.Enable {
		if _, err := url.Parse(config.OpenAI.URL); err != nil {
			return nil, fmt.Errorf("env variable 'OPENAPI_DESC_URL' parse error: %w", err)
		}
		if config.OpenAI.Model == "" {
			config.OpenAI.Model = _openaiDefaultModel
		}
	}

	// configure remote syslog server
	config.RSysLog.Enable = false
	if config.Daemon {
		if isEnv("OPN_RSYSLOG_ENABLE") {
			if isEnv("OPN_RSYSLOG_SERVER") {
				config.RSysLog.Enable = true
				config.RSysLog.Server = os.Getenv("OPN_RSYSLOG_SERVER")
				if !validHostPort(config.RSysLog.Server) {
					return nil, fmt.Errorf("env variable 'OPN_RSYSLOG_SERVER' format error, example \"192.168.0.100:5140\"")
				}
			}
		}
	}

	// configure httpd (disabled by default; only armed in daemon mode and only
	// when OPN_HTTPD_DISABLE is unset). Previously Enable defaulted to true,
	// which leaked an empty-address listener in one-shot mode and ignored the
	// OPN_HTTPD_DISABLE flag.
	config.Httpd.Enable = false
	if config.Daemon && !isEnv("OPN_HTTPD_DISABLE") {
		config.Httpd.Enable = true
		config.Httpd.Server = "127.0.0.1:6464"
		if isEnv("OPN_HTTPD_SERVER") {
			config.Httpd.Server = os.Getenv("OPN_HTTPD_SERVER")
			if !validHostPort(config.Httpd.Server) {
				return nil, fmt.Errorf("env variable 'OPN_HTTPD_SERVER' format error, example \"127.0.0.1:6464\"")
			}
		}
		config.Httpd.CAcert = os.Getenv("OPN_HTTPD_CACERT")
		config.Httpd.CAkey = os.Getenv("OPN_HTTPD_CAKEY")
		config.Httpd.CAClient = os.Getenv("OPN_HTTPD_CACLIENT")
		// startWeb chdirs into the store and never returns, so relative
		// TLS material paths are anchored to the startup directory here. An
		// unset variable must stay empty: filepath.Abs("") resolves to the
		// working directory and would arm TLS with it as the certificate file.
		for _, p := range []*string{&config.Httpd.CAcert, &config.Httpd.CAkey, &config.Httpd.CAClient} {
			if *p == "" {
				continue
			}
			if abs, absErr := filepath.Abs(*p); absErr == nil {
				*p = abs
			}
		}
		config.Httpd.Color.FG = "white"
		config.Httpd.Color.BG = "#333333"
		if isEnv("OPN_HTTPD_COLOR_FG") {
			config.Httpd.Color.FG = os.Getenv("OPN_HTTPD_COLOR_FG")
		}
		if isEnv("OPN_HTTPD_COLOR_BG") {
			config.Httpd.Color.BG = os.Getenv("OPN_HTTPD_COLOR_BG")
		}

		var s strings.Builder
		s.WriteString("<head>" + _lf + "<title>" + _app + "</title>" + _lf)
		s.WriteString("<meta charset=\"UTF-8\">" + _lf)
		s.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">" + _lf)
		s.WriteString("<link rel=\"icon\" type=\"image/png\" href=\"/favicon.ico\">" + _lf)
		css := strings.ReplaceAll(strings.ReplaceAll(_css, "%FG%", config.Httpd.Color.FG), "%BG%", config.Httpd.Color.BG)
		s.WriteString(css)
		s.WriteString(_authJS)
		// The hive index auto-refreshes into a full reload, but only when the
		// page is visible and the operator is idle: a <meta http-equiv="refresh">
		// would also reload while the auth dialog is open (throwing away the
		// typed password) and while the tab sits in the background.
		_head = s.String() + _refreshJS + "</head>" + _lf
		// Audit and config dashboard pages are static per-request renders (no
		// live polling), so they use a refresh-free head and never auto-reload.
		_headStatic = s.String() + "</head>" + _lf
		// The forced-backup dashboard polls /progress for live log lines and
		// redirects via JS once the pass ends. The meta refresh is only a
		// long fallback safety net in case JS is disabled; the dashboard
		// script removes it once it takes over navigation, so a running
		// dashboard is never bounced away mid-pass or after [ Stay ].
		_headForce := s.String() + "<meta http-equiv=\"refresh\" content=\"180; url='/'\">" + _lf + "</head>" + _lf
		// %FORCE% is left as a placeholder here and substituted per request
		// by the /force handler with the live forced-pass sequence, so the
		// dashboard can tell its own pass apart from a timer-tick pass.
		_forceRedirect = _htmlStart + _headForce + _bodyStart + _forceDashboard + _bodyEnd + _htmlEnd
	}

	// config master
	config.Sync.Enable = false
	config.Sync.validConf = false
	config.Sync.PKG.Enable = false
	if isEnv("OPN_MASTER") {
		config.Sync.Enable = true
		config.Sync.Master = os.Getenv("OPN_MASTER")
		// The Manage Plugins button on the WebUI always points at the
		// configured Master Host's firmware plugins page, even when package
		// sync (OPN_SYNC_PKG) is disabled, so the operator can manage the
		// master plugin set the hive is derived from.
		pkghost = config.Sync.Master
		pkgmaster = "https://" + config.Sync.Master + _plug
		if _, ok := os.LookupEnv("OPN_SYNC_PKG"); ok {
			config.Sync.PKG.Enable = true
		}
	}

	// unifi (the optional #<asset-tag> suffix is parsed through
	// parseServerTag, the single source of truth for the host#tag format)
	if config.Unifi.WebUI, err = checkURL("OPN_UNIFI_WEBUI"); err != nil {
		return config, err
	}
	if _, tag, valid := parseServerTag(os.Getenv("OPN_UNIFI_WEBUI")); valid {
		config.Unifi.Tag = tag
		// Strip the "#<asset-tag>" fragment from the parsed URL: the tag
		// rides in config.Unifi.Tag (rendered in the status tiles and the
		// config dashboard), while WebUI.String() is used verbatim to build
		// request paths (".../api/login"). With the fragment left in place
		// every request would target the wrong path and the whole unifi
		// backup feature would fail while the tag syntax is documented.
		if tag != "" && config.Unifi.WebUI != nil {
			config.Unifi.WebUI.Fragment = ""
		}
	}
	unifiBackupEnable.Store(false)
	unifiExportEnable.Store(false)
	if config.Unifi.WebUI != nil {
		unifiWebUI = config.Unifi.WebUI
		config.Unifi.Backup.Enable = false
		if _, ok := os.LookupEnv("OPN_UNIFI_BACKUP_USER"); ok {
			config.Unifi.Backup.User = os.Getenv("OPN_UNIFI_BACKUP_USER")
		}
		if _, ok := os.LookupEnv("OPN_UNIFI_BACKUP_SECRET"); ok {
			config.Unifi.Backup.Secret = os.Getenv("OPN_UNIFI_BACKUP_SECRET")
		}
		if config.Unifi.Backup.User != "" && config.Unifi.Backup.Secret != "" && config.Unifi.WebUI.Hostname() != "" {
			unifiBackupEnable.Store(true)
			config.Unifi.Backup.Enable = true
			if !isEnv("OPN_UNIFI_VERSION") {
				return config, errors.New("OPN_UNIFI_VERSION must contain the unifi controller version number (eg.: '5.6.9') when unifi backup is enabled")
			}
			config.Unifi.Version = os.Getenv("OPN_UNIFI_VERSION")
			if _, ok := os.LookupEnv("OPN_UNIFI_EXPORT"); ok {
				unifiExportEnable.Store(true)
				config.Unifi.Export.Enable = true
				// default to the co-located controller mongodb; only override
				// when OPN_UNIFI_MONGODB_URI is set. A parse failure of either
				// form is a configuration error, never a panic (a panic in a
				// long-running daemon is hostile even when unreachable).
				mongoURI := "mongodb://127.0.0.1:27117"
				if isEnv("OPN_UNIFI_MONGODB_URI") {
					mongoURI = os.Getenv("OPN_UNIFI_MONGODB_URI")
				}
				if config.Unifi.Export.URI, err = url.Parse(mongoURI); err != nil {
					return config, fmt.Errorf("env variable 'OPN_UNIFI_MONGODB_URI' parse error: %w", err)
				}
				config.Unifi.Export.Format = "csv"
				if d := os.Getenv("OPN_UNIFI_FORMAT"); d == "json" {
					config.Unifi.Export.Format = "json"
				}
			}
		}
	}

	//
	// WebUI Section
	//

	// prometheus
	if config.Prometheus.WebUI, err = checkURL("OPN_PROMETHEUS_WEBUI"); err != nil {
		return config, err
	}
	prometheusWebUI = config.Prometheus.WebUI

	// wazuh
	if config.Wazuh.WebUI, err = checkURL("OPN_WAZUH_WEBUI"); err != nil {
		return config, err
	}
	wazuhWebUI = config.Wazuh.WebUI

	// grafana
	if config.Grafana.WebUI, err = checkURL("OPN_GRAFANA_WEBUI"); err != nil {
		return config, err
	}
	if config.Grafana.WebUI != nil {
		grafanaWebUI = config.Grafana.WebUI
		if config.Grafana.FreeBSD, err = checkPreURL(config.Grafana.WebUI, "/d/", "OPN_GRAFANA_DASHBOARD_FREEBSD"); err != nil {
			return config, err
		}
		grafanaFreeBSD = config.Grafana.FreeBSD
		if config.Grafana.HAProxy, err = checkPreURL(config.Grafana.WebUI, "/d/", "OPN_GRAFANA_DASHBOARD_HAPROXY"); err != nil {
			return config, err
		}
		grafanaHAProxy = config.Grafana.HAProxy
		if config.Grafana.Unifi, err = checkPreURL(config.Grafana.WebUI, "/d/", "OPN_GRAFANA_DASHBOARD_UNIFI"); err != nil {
			return config, err
		}
		grafanaUnifi = config.Grafana.Unifi
	}

	// configure eMail default
	if config.Email == "" {
		config.Email = "git@opnborg"
	}

	// configure sleep for daemon mode
	sleep = "0"
	if config.Daemon {
		config.Sleep = 3600
		if sleep, ok := os.LookupEnv("OPN_SLEEP"); ok {
			var err error
			config.Sleep, err = strconv.ParseInt(sleep, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("env variable 'OPN_SLEEP' must contain a number in seconds without prefix or suffix")
			}
		}
		if config.Sleep > int64((1<<63-1)/time.Second) {
			return nil, fmt.Errorf("env variable 'OPN_SLEEP' is too large (max %d seconds)", int64((1<<63-1)/time.Second))
		}
		if config.Sleep < 10 {
			config.Sleep = 10
		}
		sleep = strconv.FormatInt(config.Sleep, 10)
	}
	return config, nil

}

// checkRequired OPN env
func checkSetRequiredOPN() bool {

	if !isEnv("OPN_APIKEY") || !isEnv("OPN_APISECRET") {
		return false
	}

	if isEnv("OPN_TARGETS") {
		members := splitTargets(os.Getenv("OPN_TARGETS"))
		if len(members) == 0 {
			return false
		}
		tg = append(tg, OPNGroup{Name: "", OPN: true, Member: members})
		return true
	}

	env := os.Environ()
	sort.Strings(env)
	var members []string
	for _, value := range env {
		name, val, found := strings.Cut(value, "=")
		if !found {
			continue
		}
		if !strings.HasPrefix(name, _opnTargetsPrefix) ||
			strings.HasPrefix(name, _opnTargetsDescPrefix) ||
			strings.HasPrefix(name, _opnTargetsImgPrefix) {
			continue
		}
		group := strings.TrimPrefix(name, _opnTargetsPrefix)
		members = append(members, splitTargets(val)...)
		desc := os.Getenv(_opnTargetsDescPrefix + group)
		imgURL := os.Getenv(_opnTargetsImgPrefix + group)
		tg = append(tg, OPNGroup{
			Name:   group,
			OPN:    true,
			Unifi:  false,
			Desc:   desc,
			ImgURL: imgURL,
			Member: splitTargets(val),
		})
	}
	if len(members) > 0 {
		_ = os.Setenv("OPN_TARGETS", strings.Join(members, ","))
		return true
	}
	return false
}

// checkRequired Unifi env
func checkSetRequiredUnifi() bool {

	// require a parseable, non-empty OPN_UNIFI_WEBUI: without a controller
	// URL the backup worker would dereference a nil config.Unifi.WebUI.
	if !isEnv("OPN_UNIFI_WEBUI") {
		return false
	}
	unifiURL, err := url.Parse(os.Getenv("OPN_UNIFI_WEBUI"))
	if err != nil || unifiURL.Hostname() == "" {
		return false // detailed checks & err analysis later
	}

	if !isEnv("OPN_UNIFI_BACKUP_USER") || !isEnv("OPN_UNIFI_BACKUP_SECRET") {
		return false
	}

	// add unifi group (a URL hostname never carries a comma, so the
	// controller is always the group's single member)
	tg = append(tg, OPNGroup{
		Name:   "UNIFI CONTROLLER",
		OPN:    false,
		Unifi:  true,
		Desc:   os.Getenv("OPN_UNIFI_BACKUP_DESC"),
		ImgURL: os.Getenv("OPN_UNIFI_BACKUP_IMGURL"),
		Member: []string{unifiURL.Hostname()},
	})
	return true
}
