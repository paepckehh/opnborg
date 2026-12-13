package opnborg

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// getConfigDashboardHandler renders a static read-only view of the OPNCall
// configuration that was parsed from the environment at Setup() time. The page
// is reachable via the "[ Config Dashboard ]" button on the main index page.
// It never exposes raw secret material (API keys, passwords, SSH keys); each
// secret-bearing field is rendered as a "set" / "not set" pill so an operator
// can verify at a glance what was understood without leaking credentials.
func getConfigDashboardHandler() http.Handler {
	h := func(r http.ResponseWriter, q *http.Request) {
		r = headHTML(r)
		switch q.Method {
		case "GET":
			writeTransportCompressedPage(getConfigDashboardHTML(q), r, q, true)
		default:
			http.Error(r, "Error: Method Not Allowed (405) ["+q.Method+"]", http.StatusMethodNotAllowed)
		}
	}
	return http.HandlerFunc(h)
}

// getConfigDashboardHTML assembles the full config dashboard document.
func getConfigDashboardHTML(q *http.Request) string {
	var s strings.Builder
	s.WriteString(_htmlStart)
	s.WriteString(_headStatic)
	s.WriteString(_bodyStart)
	s.WriteString(getBodyHead(q))
	s.WriteString(getConfigNavi())
	s.WriteString(renderConfigDashboard(_cfg))
	s.WriteString(_bodyFooter)
	s.WriteString(_bodyEnd)
	s.WriteString(_htmlEnd)
	return s.String()
}

// getConfigNavi is the top navigation for the config dashboard page. It links
// back to the main hive index and exposes the same external monitoring links as
// the index page so the dashboard is not a dead end.
func getConfigNavi() string {
	var s strings.Builder
	s.WriteString("<nav>")
	s.WriteString("<a href=\"/\"><button>[ &larr; Hive Index ]</button></a>")
	s.WriteString(getNavi())
	s.WriteString("</nav>")
	return s.String()
}

// renderConfigDashboard builds the dashboard body from the live config handle.
// A nil handle (the httpd not yet armed in tests) collapses to a placeholder.
func renderConfigDashboard(config *OPNCall) string {
	if config == nil {
		return "<div class=\"dashboard\"><h2>BorgCONFIG</h2><div class=\"dash-row\"><span class=\"dash-value dash-muted\">awaiting config</span></div></div>"
	}
	var s strings.Builder
	s.WriteString("<div class=\"dashboard\">")
	s.WriteString("<h2>BorgCONFIG &middot; Parsed Environment</h2>")
	s.WriteString("<p class=\"cfg-intro\">Snapshot of the configuration understood by opnborg at startup. Secret fields are masked.</p>")
	s.WriteString("<div class=\"dashboard-grid\">")

	s.WriteString(renderGeneralPanel(config))
	s.WriteString(renderOPNPanel(config))
	s.WriteString(renderAuthPanel(config))
	s.WriteString(renderSyncPanel(config))
	s.WriteString(renderGitPanel(config))
	s.WriteString(renderOllamaPanel(config))
	s.WriteString(renderOpenAIPanel(config))
	s.WriteString(renderHttpdPanel(config))
	s.WriteString(renderUnifiPanel(config))
	s.WriteString(renderMonitoringPanel(config))

	s.WriteString("</div></div>")
	s.WriteString(renderRawEnvSection())
	return s.String()
}

// renderGeneralPanel covers the top-level runtime switches and identity fields.
func renderGeneralPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">General</div>")
	writeDashRow(&s, "Application Name", html.EscapeString(c.AppName))
	writeDashRow(&s, "Daemon Mode", boolPill(c.Daemon))
	writeDashRow(&s, "Debug Logs", boolPill(c.Debug))
	writeDashRow(&s, "Poll Interval", strconv.FormatInt(c.Sleep, 10)+" s")
	writeDashRow(&s, "Store Path", html.EscapeString(c.Path))
	writeDashRow(&s, "Committer Email", html.EscapeString(c.Email))
	s.WriteString("</div>")
	return s.String()
}

// renderOPNPanel covers the OPNsense hive backup configuration.
func renderOPNPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">OPNsense Backup</div>")
	writeDashRow(&s, "Enabled", boolPill(c.Enable))
	writeDashRowBelow(&s, "Targets (raw)", maskIfEmpty(formatTargetsDisplay(c.Targets)))
	writeDashRow(&s, "API Key", secretPill(c.Key))
	writeDashRow(&s, "API Secret", secretPill(c.Secret))
	writeDashRow(&s, "TLS Key Pin", secretPill(c.TLSKeyPin))
	s.WriteString("</div>")
	return s.String()
}

// renderSyncPanel covers the master / package-sync feature.
func renderSyncPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Master &amp; Package Sync</div>")
	writeDashRow(&s, "Sync Enabled", boolPill(c.Sync.Enable))
	writeDashRow(&s, "Master Host", maskIfEmpty(html.EscapeString(c.Sync.Master)))
	writeDashRow(&s, "Package Sync", boolPill(c.Sync.PKG.Enable))
	// The package list is read through the guarded getSyncPKG snapshot: the
	// main loop rewrites config.Sync.PKG.Packages on every master read, so
	// reading the config field here (httpd request goroutine) would race on
	// the slice header.
	if pkgs := splitPlugins(getSyncPKG()); c.Sync.PKG.Enable && len(pkgs) > 0 {
		writeDashRow(&s, "Packages", html.EscapeString(strings.Join(pkgs, ", ")))
	}
	s.WriteString("</div>")
	return s.String()
}

// renderGitPanel covers the local-git storage management and upstream sync.
func renderGitPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Git Storage</div>")
	writeDashRow(&s, "Git Management", boolPill(c.Git.Enable))
	writeDashRow(&s, "Upstream URL", maskIfEmpty(html.EscapeString(redactURLString(c.Git.Upstream))))
	writeDashRow(&s, "SSH Key Path", maskIfEmpty(html.EscapeString(c.Git.SSHKey)))
	s.WriteString("</div>")
	return s.String()
}

// renderOllamaPanel covers the Ollama-assisted commit message feature: the
// parsed OLLAMA_DESC_URL / OLLAMA_DESC_MODEL env vars and a live probe of the
// daemon. The probe (ollamaHealthCheck) reports three layered signals so an
// operator can tell at a glance whether the feature is wired, the daemon is
// reachable, the REST API answers, and the configured model is loaded. The
// probe runs on every dashboard render with a short timeout so a wedged daemon
// never stalls the page.
func renderOllamaPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Ollama Commit Messages</div>")
	writeDashRow(&s, "Feature Enabled", boolPill(c.Ollama.Enable))
	writeDashRow(&s, "REST API URL", maskIfEmpty(html.EscapeString(c.Ollama.URL)))
	writeDashRow(&s, "Model", maskIfEmpty(html.EscapeString(c.Ollama.Model)))
	if c.Ollama.Enable {
		h := ollamaHealthCheck(c)
		writeDashRow(&s, "Server Reachable", triStatePill(h.ServerReachable))
		writeDashRow(&s, "REST API Ready", triStatePill(h.APIReady))
		writeDashRow(&s, "Model Ready", triStatePill(h.ModelReady))
		if h.Err != "" {
			writeDashRow(&s, "Probe Error", "<span class=\"dash-err\">"+html.EscapeString(h.Err)+"</span>")
		} else if h.ModelReady {
			writeDashRow(&s, "Probe State", "<span class=\"dash-ok\">ok</span>")
		}
	}
	s.WriteString("</div>")
	return s.String()
}

// renderOpenAIPanel covers the OpenAI-compatible commit message fallback
// feature: the parsed OPENAPI_DESC_URL / OPENAPI_DESC_MODEL / OPENAPI_DESC_TOKEN
// env vars and a live probe of the server. The probe (openaiHealthCheck)
// reports three layered signals so an operator can tell at a glance whether
// the fallback is wired, the server is reachable, the REST API answers, and
// the configured model is available. The probe runs on every dashboard
// render with a short timeout so a wedged server never stalls the page. The
// token is shown as a set/not-set pill (never the raw value) so an operator
// can verify it was understood without leaking the secret. When the feature
// is enabled the panel also shows the probe endpoint URL, the HTTP status
// code, the number of models found, and a truncated list of available model
// names so an operator can spot a mismatch (e.g. a typo in the model name or
// a server that loaded a different model set).
func renderOpenAIPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">OpenAI Commit Messages</div>")
	writeDashRow(&s, "Feature Enabled", boolPill(c.OpenAI.Enable))
	writeDashRowHTML(&s, "<code>OPENAPI_DESC_URL</code>", maskIfEmpty(html.EscapeString(c.OpenAI.URL)))
	writeDashRowHTML(&s, "<code>OPENAPI_DESC_MODEL</code>", maskIfEmpty(html.EscapeString(c.OpenAI.Model)))
	writeDashRowHTML(&s, "<code>OPENAPI_DESC_TOKEN</code>", secretPill(c.OpenAI.Token))
	if c.OpenAI.Enable {
		h := openaiHealthCheck(c)
		writeDashRow(&s, "Server Reachable", triStatePill(h.ServerReachable))
		writeDashRow(&s, "REST API Ready", triStatePill(h.APIReady))
		writeDashRow(&s, "Model Ready", triStatePill(h.ModelReady))
		if h.Endpoint != "" {
			writeDashRow(&s, "Probe Endpoint", "<code>"+html.EscapeString(h.Endpoint)+"</code>")
		}
		if h.HTTPStatus != "" {
			writeDashRow(&s, "HTTP Status", "<code>"+html.EscapeString(h.HTTPStatus)+"</code>")
		}
		if h.APIReady {
			writeDashRow(&s, "Models Found", strconv.Itoa(h.ModelCount))
			if len(h.AvailableModels) > 0 {
				writeDashRowBelow(&s, "Available Models", renderModelList(h.AvailableModels))
			}
		}
		if h.Err != "" {
			writeDashRow(&s, "Probe Error", "<span class=\"dash-err\">"+html.EscapeString(h.Err)+"</span>")
		} else if h.ModelReady {
			writeDashRow(&s, "Probe State", "<span class=\"dash-ok\">ok</span>")
		}
	}
	s.WriteString("</div>")
	return s.String()
}

// renderModelList renders a slice of model IDs as inline chips, capped at
// 20 entries so a server with hundreds of models does not blow up the
// dashboard. A "+N more" suffix is appended when truncated.
func renderModelList(models []string) string {
	max := 20
	var b strings.Builder
	for i, m := range models {
		if i >= max {
			b.WriteString("<span class=\"dash-muted\">+")
			b.WriteString(strconv.Itoa(len(models) - max))
			b.WriteString(" more</span>")
			break
		}
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString("<span class=\"target-chip\">")
		b.WriteString(html.EscapeString(m))
		b.WriteString("</span>")
	}
	return b.String()
}
func renderHttpdPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Internal WebUI</div>")
	writeDashRow(&s, "Httpd Enabled", boolPill(c.Httpd.Enable))
	if c.Httpd.Enable {
		writeDashRow(&s, "Listen Address", html.EscapeString(c.Httpd.Server))
		writeDashRow(&s, "TLS Cert", maskIfEmpty(html.EscapeString(c.Httpd.CAcert)))
		writeDashRow(&s, "TLS Key", maskIfEmpty(html.EscapeString(c.Httpd.CAkey)))
		writeDashRow(&s, "mTLS Client CA", maskIfEmpty(html.EscapeString(c.Httpd.CAClient)))
		writeDashRow(&s, "Theme FG", html.EscapeString(c.Httpd.Color.FG))
		writeDashRow(&s, "Theme BG", html.EscapeString(c.Httpd.Color.BG))
	}
	s.WriteString("</div>")
	return s.String()
}

// renderUnifiPanel covers the Unifi controller backup, export, and autoBackup
// folder-watch features.
func renderUnifiPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Unifi</div>")
	if c.Unifi.WebUI != nil {
		writeDashRow(&s, "Controller WebUI", html.EscapeString(c.Unifi.WebUI.String()))
	} else {
		writeDashRow(&s, "Controller WebUI", "<span class=\"dash-muted\">not set</span>")
	}
	writeDashRow(&s, "Asset Tag", maskIfEmpty(html.EscapeString(c.Unifi.Tag)))
	writeDashRow(&s, "Controller Version", maskIfEmpty(html.EscapeString(c.Unifi.Version)))
	writeDashRow(&s, "Web Fetch Backup", boolPill(c.Unifi.Backup.Enable))
	if c.Unifi.Backup.Enable {
		writeDashRow(&s, "Backup User", html.EscapeString(c.Unifi.Backup.User))
		writeDashRow(&s, "Backup Secret", secretPill(c.Unifi.Backup.Secret))
	}
	writeDashRow(&s, "Inventory Export", boolPill(c.Unifi.Export.Enable))
	if c.Unifi.Export.Enable {
		writeDashRow(&s, "Export Format", html.EscapeString(c.Unifi.Export.Format))
		if c.Unifi.Export.URI != nil {
			writeDashRow(&s, "MongoDB URI", html.EscapeString(redactURLCredentials(c.Unifi.Export.URI)))
		}
	}
	writeDashRow(&s, "AutoBackup Watch", boolPill(c.Unifi.Watch.Enable))
	if c.Unifi.Watch.SetupErr != "" {
		writeDashRow(&s, "Setup Error", "<span class=\"dash-err\">"+html.EscapeString(c.Unifi.Watch.SetupErr)+"</span>")
	}
	if c.Unifi.Watch.Enable {
		writeDashRow(&s, "Watch Folder", html.EscapeString(c.Unifi.Watch.Path))
		writeDashRow(&s, "Meta Marker", html.EscapeString(c.Unifi.Watch.Meta))
	}
	// runtime sync stats (guarded by unifiWatchMutex in srvUnifiWatch.go)
	unifiWatchMutex.Lock()
	lastSyncTS := c.Unifi.Watch.LastSyncTS
	lastSyncErr := c.Unifi.Watch.LastSyncErr
	sourceFiles := c.Unifi.Watch.SourceFiles
	syncedFiles := c.Unifi.Watch.SyncedFiles
	skippedFiles := c.Unifi.Watch.SkippedFiles
	lastFile := c.Unifi.Watch.LastFile
	unifiWatchMutex.Unlock()
	if c.Unifi.Watch.Enable {
		writeDashRow(&s, "Source Files", strconv.Itoa(sourceFiles))
		writeDashRow(&s, "Last Synced", strconv.Itoa(syncedFiles))
		writeDashRow(&s, "Skipped (dup)", strconv.Itoa(skippedFiles))
		if lastFile != "" {
			writeDashRow(&s, "Last File", html.EscapeString(lastFile))
		}
		lastSync := "n/a"
		if !lastSyncTS.IsZero() {
			lastSync = lastSyncTS.UTC().Format(time.RFC3339)
		}
		writeDashRow(&s, "Last Sync Pass", lastSync)
		if lastSyncErr != "" {
			writeDashRow(&s, "Sync Error", "<span class=\"dash-err\">"+html.EscapeString(lastSyncErr)+"</span>")
		} else if c.Unifi.Watch.Enable && !lastSyncTS.IsZero() {
			writeDashRow(&s, "Sync State", "<span class=\"dash-ok\">ok</span>")
		}
	}
	s.WriteString("</div>")
	return s.String()
}

// renderMonitoringPanel covers the optional external monitoring dashboard links.
func renderMonitoringPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Monitoring Links</div>")
	writeDashRow(&s, "Prometheus", urlCell(c.Prometheus.WebUI))
	writeDashRow(&s, "Wazuh", urlCell(c.Wazuh.WebUI))
	writeDashRow(&s, "Grafana", urlCell(c.Grafana.WebUI))
	writeDashRow(&s, "Grafana FreeBSD", urlCell(c.Grafana.FreeBSD))
	writeDashRow(&s, "Grafana HAProxy", urlCell(c.Grafana.HAProxy))
	writeDashRow(&s, "Grafana Unifi", urlCell(c.Grafana.Unifi))
	s.WriteString("</div>")
	return s.String()
}

// writeDashRow emits a single label/value row in a dashboard panel.
func writeDashRow(s *strings.Builder, label, value string) {
	s.WriteString("<div class=\"dash-row\"><span class=\"dash-label\">")
	s.WriteString(html.EscapeString(label))
	s.WriteString("</span><span class=\"dash-value\">")
	s.WriteString(value)
	s.WriteString("</span></div>")
}

// writeDashRowHTML emits a single label/value row whose label is trusted,
// code-authored HTML (e.g. a <code> env-var name) and must NOT be escaped.
// The value is written verbatim, exactly like writeDashRow.
func writeDashRowHTML(s *strings.Builder, label, value string) {
	s.WriteString("<div class=\"dash-row\"><span class=\"dash-label\">")
	s.WriteString(label)
	s.WriteString("</span><span class=\"dash-value\">")
	s.WriteString(value)
	s.WriteString("</span></div>")
}

// writeDashRowBelow emits a label on its own line, with the value rendered
// directly underneath (left-aligned, wrapping). Used for multi-unit lists
// such as "Targets (raw)" so the chips flow below the label instead of being
// squeezed into the right-aligned value column.
func writeDashRowBelow(s *strings.Builder, label, value string) {
	s.WriteString("<div class=\"dash-row dash-row-below\"><span class=\"dash-label\">")
	s.WriteString(html.EscapeString(label))
	s.WriteString("</span><span class=\"dash-value dash-value-below\">")
	s.WriteString(value)
	s.WriteString("</span></div>")
}

// boolPill renders a boolean as a coloured pill.
func boolPill(b bool) string {
	if b {
		return "<span class=\"dash-ok\">on</span>"
	}
	return "<span class=\"dash-muted\">off</span>"
}

// triStatePill renders a probe result as a green "yes" or red "no" pill. Unlike
// boolPill (on/off for config switches), the Ollama probe rows report whether a
// live check succeeded, so a failure is an actionable error rather than a
// neutral "off".
func triStatePill(ok bool) string {
	if ok {
		return "<span class=\"dash-ok\">yes</span>"
	}
	return "<span class=\"dash-err\">no</span>"
}

// secretPill renders a "set" / "not set" pill for a secret field, never
// exposing the underlying value.
func secretPill(v string) string {
	if v == "" {
		return "<span class=\"dash-muted\">not set</span>"
	}
	return "<span class=\"dash-warn\">set (masked)</span>"
}

// maskIfEmpty renders a value or a muted "not set" placeholder when empty.
func maskIfEmpty(v string) string {
	if v == "" {
		return "<span class=\"dash-muted\">not set</span>"
	}
	return v
}

// formatTargetsDisplay renders a comma-separated target list (OPN_TARGETS or an
// OPN_TARGETS_<GROUP> value) with '#' as the target unit separator, as used on
// the config dashboard and the raw environment output. Empty entries produced
// by trailing/doubled commas are dropped.
// formatTargetsDisplay renders a comma-separated target list (OPN_TARGETS or an
// OPN_TARGETS_<GROUP> value) as one styled chip per target unit, so the host and
// its optional '#<asset-tag>' suffix stay visually grouped and the unit
// boundaries are unambiguous (joining units with '#' would collide with the
// in-unit '#tag' separator, e.g. "opn01.lan#RACK-PROD01#opn02.lan#RACK-PROD02").
// Empty entries from trailing/doubled commas are dropped; whitespace is trimmed.
// The returned string is already HTML-safe and must NOT be passed through
// html.EscapeString again.
func formatTargetsDisplay(raw string) string {
	parts := strings.Split(raw, ",")
	var b strings.Builder
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString("<span class=\"target-chip\">")
		b.WriteString(html.EscapeString(p))
		b.WriteString("</span>")
	}
	return b.String()
}

// isTargetEnvName reports whether name is a target-list env var whose value is
// a comma-separated list of target units (OPN_TARGETS or OPN_TARGETS_<GROUP>,
// excluding the _DESC_ and _IMGURL_ variants).
func isTargetEnvName(name string) bool {
	if name == "OPN_TARGETS" {
		return true
	}
	if strings.HasPrefix(name, _opnTargetsPrefix) &&
		!strings.HasPrefix(name, _opnTargetsDescPrefix) &&
		!strings.HasPrefix(name, _opnTargetsImgPrefix) {
		return true
	}
	return false
}

// urlCell renders a *url.URL as a clickable link, or a muted placeholder.
// A nil pointer is handled explicitly because a nil *url.URL wrapped in an
// interface is itself non-nil and would panic when String() dereferences it.
func urlCell(u *url.URL) string {
	if u == nil {
		return "<span class=\"dash-muted\">not set</span>"
	}
	return "<a href=\"" + html.EscapeString(u.String()) + "\" target=\"_blank\">" + html.EscapeString(u.String()) + "</a>"
}

// redactURLCredentials renders a URL with any embedded userinfo replaced by a
// placeholder. Connection strings (a MongoDB URI in particular) routinely carry
// a username/password pair, and the config dashboard is served to
// unauthenticated monitoring sessions, so the credential part must never be
// echoed back. A URL without userinfo is returned unchanged so the panel still
// shows the actual connection target.
func redactURLCredentials(u *url.URL) string {
	if u == nil {
		return ""
	}
	if u.User == nil {
		return u.String()
	}
	redacted := *u
	redacted.User = url.User("redacted")
	return redacted.String()
}

// redactURLString redacts embedded userinfo of a URL given as a raw string.
// Anything that does not parse as a URL is returned unchanged; the caller
// escapes the result for HTML.
func redactURLString(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return redactURLCredentials(u)
}

// _rawEnvNames is the fixed list of OPN_* environment variables recognised by
// opnborg's Setup(). Variables that are NOT in this list but carry the OPN_
// prefix are surfaced in a separate "unrecognised" subsection so an operator can
// spot typos or stale config. Group-scoped vars (OPN_TARGETS_<GROUP>,
// OPN_TARGETS_DESC_<GROUP>, OPN_TARGETS_IMGURL_<GROUP>) are matched by prefix.
var _rawEnvNames = []string{
	"OPN_APIKEY",
	"OPN_APISECRET",
	"OPN_TLSKEYPIN",
	"OPN_PATH",
	"OPN_EMAIL",
	"OPN_TARGETS",
	"OPN_NODAEMON",
	"OPN_DEBUG",
	"OPN_NOCOLOR",
	"OPN_GIT_ENABLE",
	"OPN_GIT_UPSTREAM",
	"OPN_GIT_SSH_KEY",
	"OPN_GIT_SSH_HOSTKEY",
	"OPN_RSYSLOG_ENABLE",
	"OPN_RSYSLOG_SERVER",
	"OPN_HTTPD_DISABLE",
	"OPN_HTTPD_SERVER",
	"OPN_HTTPD_CACERT",
	"OPN_HTTPD_CAKEY",
	"OPN_HTTPD_CACLIENT",
	"OPN_HTTPD_COLOR_FG",
	"OPN_HTTPD_COLOR_BG",
	"OPN_MASTER",
	"OPN_SYNC_PKG",
	"OPN_TLS_MIN_VERSION",
	"OPN_TLS_MAX_VERSION",
	"OPN_UNIFI_WEBUI",
	"OPN_UNIFI_BACKUP_USER",
	"OPN_UNIFI_BACKUP_SECRET",
	"OPN_UNIFI_BACKUP_DESC",
	"OPN_UNIFI_BACKUP_IMGURL",
	"OPN_UNIFI_VERSION",
	"OPN_UNIFI_EXPORT",
	"OPN_UNIFI_MONGODB_URI",
	"OPN_UNIFI_FORMAT",
	"OPN_UNIFI_WATCH_PATH",
	"OPN_PROMETHEUS_WEBUI",
	"OPN_WAZUH_WEBUI",
	"OPN_GRAFANA_WEBUI",
	"OPN_GRAFANA_DASHBOARD_FREEBSD",
	"OPN_GRAFANA_DASHBOARD_HAPROXY",
	"OPN_GRAFANA_DASHBOARD_UNIFI",
	"OPN_SLEEP",
	"OPN_AUTH_HASH",
	"OPN_AUTH_SALT",
}

// _rawEnvSecrets are env vars whose values must never be echoed verbatim. They
// are rendered as a "set (masked)" pill instead.
var _rawEnvSecrets = map[string]bool{
	"OPN_APIKEY":              true,
	"OPN_APISECRET":           true,
	"OPN_TLSKEYPIN":           true,
	"OPN_GIT_SSH_KEY":         true,
	"OPN_UNIFI_BACKUP_SECRET": true,
	// OPN_UNIFI_MONGODB_URI is a connection string and routinely embeds a
	// username/password pair (mongodb://user:pass@host:port/db). The config
	// dashboard is served to unauthenticated monitoring sessions, so the raw
	// value must never be echoed back.
	"OPN_UNIFI_MONGODB_URI": true,
	"OPN_HTTPD_CAKEY":       true,
	"OPN_AUTH_HASH":         true,
	"OPN_AUTH_SALT":         true,
}

// _rawEnvPrefixGroups are OPN_ variable prefixes that define an open family of
// recognised group-scoped variables (the suffix is a free-form group name).
var _rawEnvPrefixGroups = []string{
	"OPN_TARGETS_",
	"OPN_TARGETS_DESC_",
	"OPN_TARGETS_IMGURL_",
}

// rawEnvRecognised returns the sorted list of OPN_* variable names the config
// dashboard knows about: the fixed _rawEnvNames set plus every group-scoped
// variable actually present in live (the <GROUP> suffix space is unbounded, so
// those are only listed when set). Every variable opnborg's Setup() consumes
// belongs in _rawEnvNames; anything else is reported by rawEnvUnknown.
func rawEnvRecognised(live map[string]string) []string {
	recognised := make([]string, 0, len(_rawEnvNames)+8)
	recognised = append(recognised, _rawEnvNames...)
	for name := range live {
		if !strings.HasPrefix(name, "OPN_") {
			continue
		}
		if groupScopedEnvName(name) {
			recognised = append(recognised, name)
		}
	}
	sort.Strings(recognised)
	return recognised
}

// rawEnvUnknown returns the sorted OPN_* names present in live that opnborg
// does not consume, so the dashboard can flag likely typos or stale config.
func rawEnvUnknown(live map[string]string) []string {
	known := make(map[string]bool, len(_rawEnvNames))
	for _, name := range _rawEnvNames {
		known[name] = true
	}
	var unknown []string
	for name := range live {
		if !strings.HasPrefix(name, "OPN_") || known[name] || groupScopedEnvName(name) {
			continue
		}
		unknown = append(unknown, name)
	}
	sort.Strings(unknown)
	return unknown
}

// groupScopedEnvName reports whether name belongs to one of the group-scoped
// OPN_ variable families (OPN_TARGETS_<GROUP> plus its _DESC_ / _IMGURL_
// variants), whose suffix is a free-form operator-chosen group name.
func groupScopedEnvName(name string) bool {
	for _, pfx := range _rawEnvPrefixGroups {
		if strings.HasPrefix(name, pfx) {
			return true
		}
	}
	return false
}

// renderRawEnvSection emits a full-width "Raw Environment" section that lists
// every recognised OPN_* env var (whether set or not) followed by any other
// OPN_-prefixed vars present in the process environment that opnborg does NOT
// recognise. Secret-bearing vars are masked. The list is sourced from the live
// process environment at render time so it always reflects what the daemon
// actually saw.
func renderRawEnvSection() string {
	live := make(map[string]string)
	for _, kv := range os.Environ() {
		name, val, found := strings.Cut(kv, "=")
		if !found {
			continue
		}
		live[name] = val
	}

	// Build the recognised list: fixed names plus group-scoped vars present in
	// the environment. Group-scoped vars are only shown when actually set (the
	// suffix space is unbounded).
	recognised := rawEnvRecognised(live)

	// Determine which live OPN_ vars were NOT recognised (typos / stale).
	unknown := rawEnvUnknown(live)

	var s strings.Builder
	s.WriteString("<div class=\"dashboard\">")
	s.WriteString("<h2>BorgCONFIG &middot; Raw Environment</h2>")
	s.WriteString("<p class=\"cfg-intro\">Every OPN_* env var recognised by opnborg, with the raw value as seen by the process. Secret-bearing vars are masked. Unset vars are shown as <span class=\"dash-muted\">not set</span>.</p>")
	s.WriteString("<div class=\"raw-env-grid\">")
	for _, name := range recognised {
		s.WriteString("<div class=\"raw-env-row\"><span class=\"raw-env-name\">")
		s.WriteString(html.EscapeString(name))
		s.WriteString("</span><span class=\"raw-env-val\">")
		s.WriteString(renderRawEnvValue(name, live[name]))
		s.WriteString("</span></div>")
	}
	s.WriteString("</div>")

	if len(unknown) > 0 {
		s.WriteString("<h3 class=\"raw-env-sub\">Unrecognised OPN_* vars present in environment</h3>")
		s.WriteString("<p class=\"cfg-intro\">These OPN_-prefixed vars are set but not consumed by opnborg; likely typos or stale config.</p>")
		s.WriteString("<div class=\"raw-env-grid raw-env-unknown\">")
		for _, name := range unknown {
			s.WriteString("<div class=\"raw-env-row\"><span class=\"raw-env-name\">")
			s.WriteString(html.EscapeString(name))
			// A name opnborg does not consume may be a mistyped secret var
			// (OPN_API_SECRET for OPN_APISECRET): its value is of no
			// diagnostic use here and this page is served unauthenticated.
			s.WriteString("</span><span class=\"raw-env-val\"><span class=\"dash-warn\">set (value hidden)</span></span></div>")
		}
		s.WriteString("</div>")
	}

	s.WriteString("</div>")
	return s.String()
}

// renderRawEnvValue formats a single env var's value, masking secrets and
// rendering empty values as a muted "not set" pill.
func renderRawEnvValue(name, val string) string {
	if val == "" {
		return "<span class=\"dash-muted\">not set</span>"
	}
	if _rawEnvSecrets[name] {
		return "<span class=\"dash-warn\">set (masked)</span>"
	}
	if name == "OPN_GIT_UPSTREAM" {
		return "<code>" + html.EscapeString(redactURLString(val)) + "</code>"
	}
	if isTargetEnvName(name) {
		return formatTargetsDisplay(val)
	}
	return "<code>" + html.EscapeString(val) + "</code>"
}

// renderAuthPanel renders the "Authentication" tile on the config dashboard.
// It shows the current WebUI mode (monitoring vs admin), whether the
// OPN_AUTH_HASH / OPN_AUTH_SALT credentials are armed, and a button that
// opens the credential generator so the operator can create the two env
// vars for a chosen password (Argon2id, time=8, memory=64 MiB, threads=1,
// keylen=64). The generator is always available — even when credentials
// are already armed — so an operator can generate a fresh pair at any
// time. The password itself is never stored; opnborg only displays the
// derived env values once for the operator to copy into the daemon
// environment and restart.
func renderAuthPanel(c *OPNCall) string {
	var s strings.Builder
	s.WriteString("<div class=\"dash-panel\"><div class=\"dash-title\">Authentication</div>")
	mode := "<span class=\"dash-ok\">monitoring (default)</span>"
	if c != nil && adminEnabled.Load() {
		mode = "<span class=\"dash-warn\">admin (authenticated session)</span>"
	}
	writeDashRow(&s, "Current Mode", mode)
	writeDashRow(&s, "Credentials", secretPillOpnAuth())
	writeDashRow(&s, "KDF", "Argon2id &middot; time=8 &middot; memory=64 MiB &middot; threads=1 &middot; keylen=64")
	if authCredentialsEnabled() {
		writeDashRow(&s, "Login", "<span class=\"dash-ok\">armed</span> (nav-bar [ Authenticate ] button)")
	} else {
		writeDashRow(&s, "Login", "<span class=\"dash-muted\">not armed</span>")
	}
	s.WriteString("<div class=\"auth-panel-actions\">")
	s.WriteString("<a href=\"/auth-hash\" class=\"btn btn-force\">[ Create Authentication Env Vars ]</a>")
	s.WriteString("</div>")
	if authCredentialsEnabled() {
		s.WriteString("<p class=\"cfg-intro\">Generate a new password/salt pair to replace the current credentials. " +
			"Copy both derived values into the opnborg environment and restart the daemon to apply them.</p>")
	} else {
		s.WriteString("<p class=\"cfg-intro\">Enter your admin password on the generator page; opnborg derives " +
			"<code>OPN_AUTH_HASH</code> and <code>OPN_AUTH_SALT</code> for you. Copy both into the opnborg environment and restart the daemon to arm admin mode.</p>")
	}
	s.WriteString("</div>")
	return s.String()
}

// secretPillOpnAuth renders the credential set/not-set pill for the
// OPN_AUTH_HASH + OPN_AUTH_SALT pair (values are never displayed).
func secretPillOpnAuth() string {
	if authCredentialsEnabled() {
		return "<span class=\"dash-warn\">set (masked)</span>"
	}
	return "<span class=\"dash-muted\">not set</span>"
}
