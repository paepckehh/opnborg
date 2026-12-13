package opnborg

import (
	"html"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	_dash = "/ui/core/dashboard"
	_fwup = "/ui/core/firmware#status"
	_plug = "/ui/core/firmware#plugins"
	_srvc = "/ui/core/service"
	_nwin = "target=\"_blank\" rel=\"noopener noreferrer\""
)

// _stateSVGReplacer strips any status SVG from a previously rendered status
// tile so the failure path can re-render it with the failure indicator while
// preserving the meta boxes.
var _stateSVGReplacer = strings.NewReplacer(
	_ok, "",
	_na, "",
	_fail, "",
	_degraded, "",
	_unifi, "",
)

// _errBoxReplacer strips the error meta box of a previous failed pass. A host
// that keeps failing re-renders its own tile, so without this the tile grows
// by one error box per pass and shows stale reasons from earlier passes. The
// reason is HTML-escaped before it is embedded, so the box holds no nested div
// and the non-greedy match always stops at the box's closing tags.
var _errBoxReplacer = regexp.MustCompile(`(?s)<div class="meta-box meta-err">.*?</span></div>`)

// failTile re-renders a stripped status tile with the failure indicator
// prefixed, preserving whatever meta boxes the tile already carried.
func failTile(status string) string {
	status = _stateSVGReplacer.Replace(status)
	status = _errBoxReplacer.ReplaceAllString(status, "")
	status = strings.Replace(status, "<div class=\"member-status\"></div>", "", 1)
	return "<div class=\"member-status\">" + _fail + "</div>" + status
}

// setOPNStatus sets the hive member server status
func setOPNStatus(config *OPNCall, server, tag, notice string, id int, ts time.Time, degraded, ok bool) {
	year, month, _ := ts.UTC().Date()
	archive := filepath.Join(_archive, strconv.Itoa(year), padMonth(strconv.Itoa(int(month))))
	if ok {
		state := _ok
		// noticeBox surfaces the reason an otherwise successful pass was
		// degraded (e.g. a package install or the remote-syslog client
		// configuration failed). The status SVGs carry no placeholder text,
		// so the reason has to be rendered as its own meta box; the previous
		// strings.ReplaceAll(state, "DEGRADED", ...) silently dropped it.
		noticeBox := ""
		if degraded {
			state = _degraded
			if notice != "" {
				noticeBox = "<div class=\"meta-box meta-err\"><span class=\"meta-label\">Error</span><span class=\"meta-value\">" + html.EscapeString(notice) + "</span></div>"
			}
		}
		seen := "<div class=\"meta-box meta-last-seen\"><span class=\"meta-label\">Last Seen</span><span class=\"meta-value\">" + ts.Format(time.RFC3339) + "</span></div>"
		ver := getFirmwareVersion(config, server)
		borgSC := "<a href=\"https://" + html.EscapeString(server) + _srvc + "\" " + _nwin + "><button><img src=\"favicon.ico\" width=\"12\" height=\"12\"></button></a>"
		linkUI := "<a href=\"https://" + html.EscapeString(server) + _dash + "\" " + _nwin + "><button>[" + html.EscapeString(server) + "]</button></a>" + borgSC
		linkVS := "<a href=\"https://" + html.EscapeString(server) + _fwup + "\" " + _nwin + "><button>[" + html.EscapeString(ver) + "]</button></a>"
		linkCurrent := renderDownloadButton("/files/"+html.EscapeString(server)+"/current.xml", "[current.xml]")
		linkArchive := renderDownloadButton("/files/"+html.EscapeString(server)+"/"+archive, "[archive]")
		links := "<span class=\"member-links member-links-backup\">" + linkCurrent + linkArchive + "</span>"
		tagBox := ""
		if tag != "" {
			tagBox = "<div class=\"meta-box meta-tag\"><span class=\"meta-label\">Tag</span><span class=\"meta-value\">" + html.EscapeString(tag) + "</span></div>"
		}
		status := "<div class=\"member-status\">" + state + "</div><div class=\"member-main\"><span class=\"member-links member-links-ui\">" + linkUI + linkVS + "</span>" + links + "</div>" + seen + tagBox + noticeBox
		hiveMutex.Lock()
		hive[id] = status
		hiveMutex.Unlock()
		return
	}
	hiveMutex.Lock()
	defer hiveMutex.Unlock()
	status := failTile(hive[id])
	if notice != "" {
		status += "<div class=\"meta-box meta-err\"><span class=\"meta-label\">Error</span><span class=\"meta-value\">" + html.EscapeString(notice) + "</span></div>"
	}
	hive[id] = status
}

// setUnifiStatus
func setUnifiStatus(config *OPNCall, server, tag, notice string, ts time.Time, responsive, backup bool) {
	// lock
	unifiMutex.Lock()
	defer unifiMutex.Unlock()

	// setup
	year, month, _ := ts.UTC().Date()
	archive := filepath.Join(_archive, strconv.Itoa(year), padMonth(strconv.Itoa(int(month))))

	if responsive {
		state := _unifi
		seen := "<div class=\"meta-box meta-last-seen\"><span class=\"meta-label\">Last Seen</span><span class=\"meta-value\">" + ts.Format(time.RFC3339) + "</span></div>"
		linkUI := "<a href=\"" + html.EscapeString(config.Unifi.WebUI.String()) + "\" " + _nwin + "><button>[" + html.EscapeString(server) + "]</button></a>"
		linkCurrent := renderDownloadButton("/files/"+html.EscapeString(server)+"/current.unf", "[current.unf]")
		linkArchive := renderDownloadButton("/files/"+html.EscapeString(server)+"/"+archive, "[archive]")
		links := "<span class=\"member-links member-links-backup\">" + linkCurrent + linkArchive + "</span>"
		noticeBox := ""
		if !backup {
			state = _degraded
			// The degraded SVG carries no placeholder text, so the failure
			// reason has to be rendered as its own meta box (the previous
			// strings.ReplaceAll(state, "DEGRADED", ...) dropped it).
			if notice != "" {
				noticeBox = "<div class=\"meta-box meta-err\"><span class=\"meta-label\">Error</span><span class=\"meta-value\">" + html.EscapeString(notice) + "</span></div>"
			}
		}
		export := ""
		if config.Unifi.Export.Enable {
			ext := html.EscapeString(config.Unifi.Export.Format)
			exportCurrent := renderDownloadButton("/files/"+_uniEx+"/current."+ext, "[current."+ext+"]")
			exportArchive := renderDownloadButton("/files/"+_uniEx+"/"+archive, "[archive]")
			export = "<span class=\"member-links member-links-export\">" + exportCurrent + exportArchive + "</span>"
		}
		tagBox := ""
		if tag != "" {
			tagBox = "<div class=\"meta-box meta-tag\"><span class=\"meta-label\">Tag</span><span class=\"meta-value\">" + html.EscapeString(tag) + "</span></div>"
		}
		unifiStatus = "<div class=\"member-status\">" + state + "</div><div class=\"member-main\"><span class=\"member-links member-links-ui\">" + linkUI + "</span>" + links + export + "</div>" + seen + tagBox + noticeBox
		return
	}
	// clean status: strip any state svg, drop the now-empty status wrapper, and
	// re-render with the failure indicator while preserving the meta boxes.
	// The detailed failure reason carried in notice is rendered as an error
	// meta box, mirroring the OPN hive tile.
	unifiStatus = failTile(unifiStatus)
	if notice != "" {
		unifiStatus += "<div class=\"meta-box meta-err\"><span class=\"meta-label\">Error</span><span class=\"meta-value\">" + html.EscapeString(notice) + "</span></div>"
	}
}

// setUnifiWatchStatus renders the Unifi autoBackup folder-watch sync tile.
// It mirrors the Unifi backup tile (green when the watcher is responsive and
// the last sync succeeded, degraded otherwise) and surfaces the last sync
// date from the mtime of the autobackup_meta.json marker file plus archive
// and current backup buttons, all under the Unifi branding/logo.
func setUnifiWatchStatus(config *OPNCall, responsive, syncOK bool) {
	unifiWatchMutex.Lock()
	defer unifiWatchMutex.Unlock()

	year, month, _ := config.Unifi.Watch.LastTS.UTC().Date()
	archive := filepath.Join(_archive, strconv.Itoa(year), padMonth(strconv.Itoa(int(month))))
	lastSeen := "n/a"
	if !config.Unifi.Watch.LastTS.IsZero() {
		lastSeen = config.Unifi.Watch.LastTS.Format(time.RFC3339)
	}
	server := "unifi-autobackup"
	uiLink := ""
	if config.Unifi.WebUI != nil {
		server = config.Unifi.WebUI.Hostname()
		if server == "" {
			server = "unifi-autobackup"
		}
		uiLink = config.Unifi.WebUI.String()
	}

	if !responsive {
		unifiWatchStatus = failTile(unifiWatchStatus)
		if unifiWatchStatus == "<div class=\"member-status\">"+_fail+"</div>" {
			reason := config.Unifi.Watch.SetupErr
			if reason == "" {
				reason = "watcher unreachable"
			}
			unifiWatchStatus = "<div class=\"member-status\">" + _fail + "</div><div class=\"member-main\"><span class=\"member-meta\">Unifi autoBackup Watch: " + html.EscapeString(reason) + " Last Sync: " + lastSeen + "</span></div>"
		}
		return
	}

	state := _ok
	if !syncOK {
		state = _degraded
	}
	seen := "<div class=\"meta-box meta-last-seen\"><span class=\"meta-label\">Last Sync</span><span class=\"meta-value\">" + lastSeen + "</span></div>"
	// total files currently held in the backup store (counted from the
	// append-only sha256.db log) so the tile reflects the live store size
	// rather than per-pass synced/skipped deltas.
	totalBox := "<div class=\"meta-box meta-sync\"><span class=\"meta-label\">Total Files</span><span class=\"meta-value\">" + strconv.Itoa(archivedCount(config, _uniWatch)) + "</span></div>"
	lastFileBox := ""
	if config.Unifi.Watch.LastFile != "" {
		lastFileBox = "<div class=\"meta-box meta-file\"><span class=\"meta-label\">Last File</span><span class=\"meta-value\">" + html.EscapeString(config.Unifi.Watch.LastFile) + "</span></div>"
	}
	errBox := ""
	if config.Unifi.Watch.LastSyncErr != "" {
		errBox = "<div class=\"meta-box meta-err\"><span class=\"meta-label\">Error</span><span class=\"meta-value\">" + html.EscapeString(config.Unifi.Watch.LastSyncErr) + "</span></div>"
	}
	linkUI := "<a href=\"" + html.EscapeString(uiLink) + "\" " + _nwin + "><button>[" + html.EscapeString(server) + "]</button></a>"
	linkCurrent := renderDownloadButton("/files/"+_uniWatch+"/current.unf", "[current.unf]")
	linkArchive := renderDownloadButton("/files/"+_uniWatch+"/"+archive, "[archive]")
	links := "<span class=\"member-links member-links-backup\">" + linkCurrent + linkArchive + "</span>"
	tagBox := ""
	if config.Unifi.Tag != "" {
		tagBox = "<div class=\"meta-box meta-tag\"><span class=\"meta-label\">Tag</span><span class=\"meta-value\">" + html.EscapeString(config.Unifi.Tag) + "</span></div>"
	}
	unifiWatchStatus = "<div class=\"member-status\">" + state + "</div><div class=\"member-main\"><span class=\"member-links member-links-ui\">" + linkUI + "</span>" + links + "</div>" + seen + totalBox + lastFileBox + errBox + tagBox
}

// renderDownloadButton renders one config-file download button as an active
// link. The hive tiles are cached when a backup pass finishes, so the
// admin-only decision cannot be baked in there: the link carries the dl-btn
// marker and gateDownloadLinks locks it per request for every session that is
// not an authenticated admin. Sensitive config files (current.xml,
// current.unf, archive) must never be downloadable from an unauthenticated
// monitoring session.
func renderDownloadButton(href, label string) string {
	return "<a class=\"dl-btn\" href=\"" + href + "\" " + _nwin + "><button>" + label + "</button></a>"
}

// _dlLink matches one active download link as rendered by
// renderDownloadButton, capturing its label.
var _dlLink = regexp.MustCompile(`<a class="dl-btn" href="[^"]*" target="_blank" rel="noopener noreferrer"><button>([a-zA-Z0-9.\[\]]*)</button></a>`)

// gateDownloadLinks replaces every download link in a cached tile with a
// locked control unless the request carries a live admin session.
func gateDownloadLinks(tile string, isAdmin bool) string {
	if isAdmin {
		return tile
	}
	return _dlLink.ReplaceAllStringFunc(tile, func(m string) string {
		label := _dlLink.FindStringSubmatch(m)[1]
		if authCredentialsEnabled() {
			return lockedDownloadButton(label, "config downloads are locked in monitoring mode &#8212; authenticate to unlock", "config file downloads are locked in monitoring mode, please authenticate")
		}
		return lockedDownloadButton(label, "config downloads require admin authentication &#8212; configure credentials to unlock", "config file downloads require admin authentication, please configure OPN_AUTH_HASH and OPN_AUTH_SALT")
	})
}

// lockedDownloadButton renders the greyed-out control shown to monitoring
// sessions; clicking it explains how to authenticate.
func lockedDownloadButton(label, title, dialog string) string {
	return "<button class=\"dl-locked\" title=\"" + title + "\" onclick=\"showAuthInfoDialog('" + dialog + "')\">" + label + " &#128274;</button>"
}
