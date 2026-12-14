package opnborg

import (
	"html"
	"strings"
	"time"
)

// parseServerTag splits a "server[#asset-tag]" target entry into its host
// and optional asset tag. ok is false for malformed entries (empty host or
// more than one '#'), which the caller surfaces as a configuration error. A
// trailing "#" (empty tag) is tolerated and dropped. This helper is the
// single source of truth for the host/tag format; the status-tile init and
// the worker dispatch in srv() both parse through it so the two can never
// drift apart (see the AGENTS.md gotcha about the duplicated split).
func parseServerTag(server string) (host, tag string, ok bool) {
	s := strings.Split(strings.TrimSpace(server), "#")
	if len(s) == 2 && s[1] == "" {
		s = s[:1] // trailing "#": drop the empty tag
	}
	if len(s) > 2 || len(s[0]) == 0 {
		return "", "", false
	}
	if len(s) == 2 {
		return s[0], s[1], true
	}
	return s[0], "", true
}

// Start Server Application
func srv(config *OPNCall) error {
	// init
	var err error
	var servers []string

	// spin up internal log / display engine
	go startLog(config)

	// startup app version & state, sleep panic gate
	suffix := "[CLI-ONE-TIME-PASS-MODE]"
	if config.Daemon {
		suffix = "[DAEMON-MODE][SLEEP:" + sleep + " SECONDS]"
	}
	displayChan <- []byte("[STARTING][" + _app + "][" + SemVer + "]" + suffix)

	// arm background timer
	go func() {
		// init daily clock: track the calendar day (not the clock hour) so a
		// tick interval that is a whole multiple of 24h still detects the
		// day rollover. The previous hour-only comparison (now < last) never
		// fired for e.g. OPN_SLEEP=86400 because every tick sampled the same
		// hour, silently disabling the daily unifi backup/export re-trigger.
		lastDay := time.Now().Format("2006-01-02")
		// loop forever
		for {
			time.Sleep(time.Duration(config.Sleep) * time.Second)
			updateOPN <- true
			day := time.Now().Format("2006-01-02")
			// check for day rollover, perform unifi backup/export
			if day != lastDay {
				// Non-blocking pokes: a wedged unifi goroutine must never stall
				// this timer (and with it the whole OPN backup pacing). When a
				// pass is already queued the duplicate is dropped, mirroring the
				// /force handler semantics.
				if unifiBackupEnable.Load() {
					select {
					case updateUnifiBackup <- true:
					default:
					}
				}
				if unifiExportEnable.Load() {
					select {
					case updateUnifiExport <- true:
					default:
					}
				}
			}
			lastDay = day
		}
	}()

	// spin up internal webserver
	state := "[DISABLED]"
	if config.Httpd.Enable {
		go startWeb(config)
		state = "[ENABLED]"
	}
	displayChan <- []byte("[SERVICE][HTTPD]" + state + "[" + config.Httpd.Server + "]")

	// spin up internal rsyslog server
	state = "[DISABLED]"
	if config.RSysLog.Enable {
		go startRSysLog(config)
		state = "[ENABLED]"
	}
	displayChan <- []byte("[SERVICE][RSYSLOG]" + state)

	// spin up unifi backup server
	state = "[DISABLED]"
	// one-shot mode exits after a single pass: an unwaited Unifi worker would be cut off mid-flight
	if config.Daemon && config.Unifi.Backup.Enable {
		state = "[ENABLED]"
		// The httpd goroutine (started above) already serves the index page,
		// which reads unifiStatus under unifiMutex; the init write must take
		// the same lock or a request racing the assignment reads a torn
		// two-word string (data race per the Go memory model).
		unifiMutex.Lock()
		unifiStatus = "<div class=\"member-status\">" + _na + "</div><div class=\"member-main\"><span class=\"member-meta\">Member: " + config.Unifi.WebUI.String() + " Version: n/a Last Seen: n/a</span></div>"
		unifiMutex.Unlock()
		go srvUnifiBackup(config)
	}
	displayChan <- []byte("[SERVICE][UNIFI-BACKUP-AND-MONITORING]" + state)

	// spin up unifi asset export server
	state = "[DISABLED]"
	// one-shot mode exits after a single pass: an unwaited Unifi worker would be cut off mid-flight
	if config.Daemon && config.Unifi.Export.Enable {
		state = "[ENABLED]"
		go srvUnifiExport(config)
	}
	displayChan <- []byte("[SERVICE][UNIFI-EXPORT-ASSET-INVENTORY]" + state)

	// spin up unifi autoBackup folder watch & sync server
	state = "[DISABLED]"
	// one-shot mode exits after a single pass: an unwaited Unifi worker would be cut off mid-flight
	if config.Daemon && config.Unifi.Watch.Enable {
		state = "[ENABLED]"
		// Guarded like unifiStatus above: the httpd render path reads this
		// global under unifiWatchMutex.
		unifiWatchMutex.Lock()
		unifiWatchStatus = "<div class=\"member-status\">" + _na + "</div><div class=\"member-main\"><span class=\"member-meta\">Unifi autoBackup Watch: " + config.Unifi.Watch.Path + " Last Sync: n/a</span></div>"
		unifiWatchMutex.Unlock()
		go srvUnifiWatch(config)
	}
	displayChan <- []byte("[SERVICE][UNIFI-WATCH-FOLDER-SYNC]" + state)

	// is opnsense hive is enabled?
	state = "[DISABLED]"
	if config.Enable {
		state = "[ENABLED]"
		// setup hive: build a single sanitized worker list first so the hive
		// status tiles and the worker pass indexes stay aligned. Invalid
		// entries (empty names, empty tags) are dropped here, not skipped
		// later; otherwise a targets string like "a,,b" would shift every
		// status tile and eventually panic on a hive index out of range.
		servers = nil
		hiveMutex.Lock()
		for server := range strings.SplitSeq(config.Targets, ",") {
			host, tag, valid := parseServerTag(server)
			if !valid {
				hiveMutex.Unlock()
				displayChan <- []byte("[ERROR][CONFIGURATION] Line: " + server)
				hiveMutex.Lock()
				continue
			}
			hive = append(hive, "<div class=\"member-status\">"+_na+"</div><div class=\"member-main\"><span class=\"member-meta\">Member: "+html.EscapeString(host)+" Version: n/a Last Seen: n/a</span></div>")
			if tag != "" {
				hive[len(hive)-1] += "<div class=\"meta-box meta-tag\"><span class=\"meta-label\">Tag</span><span class=\"meta-value\">" + html.EscapeString(tag) + "</span></div>"
			}
			servers = append(servers, server)
		}
		// The httpd goroutine (started above) already serves getHive(), which
		// reads the hive slice under hiveMutex; the init appends must take the
		// same lock or a request racing the append can read a reallocating
		// slice header.
		hiveMutex.Unlock()
		// publish the target count for the forced-backup progress dashboard
		// (real progress: servers done / targets)
		progressTargets.Store(int64(len(servers)))
	}
	displayChan <- []byte("[SERVICE][OPN-BACKUP-AND-MONITORING]" + state)

	// ensure the backup storage git repo is initialised before the first
	// worker pass runs, so the .git metadata and .gitignore exist up front.
	if config.Git.Enable {
		if err := gitInit(config); err != nil {
			displayChan <- []byte("[GIT][REPO][INIT][FAIL] " + err.Error())
			return err
		}
		displayChan <- []byte("[GIT][REPO][INIT][" + config.Path + "]")
	}

	// main loop
	for {
		// is opnsense hive is enabled
		if config.Enable {

			// At boot (init) the resolver regularly lags behind the daemon
			// start (systemd-resolved answering "server misbehaving" until
			// the interfaces and upstream are up). An ungated first pass
			// burned all its fetch attempts within seconds and marked every
			// member FAIL until the next tick, so hold the pass until the
			// configured fetch targets resolve (bounded: see netgate.go).
			awaitNetGate(config, "BACKUP", netGateMaxWait)

			// fetch target configuration from master server
			if config.Sync.Enable {
				config.Sync.validConf = true
				config, err = readMasterConf(config)
				if err != nil {
					config.Sync.validConf = false
					displayChan <- []byte("[ERROR][UNABLE-TO-READ-MASTER-CONFIG]" + err.Error())
				}
			}

			// spinup individual worker for every server
			if config.Debug {
				displayChan <- []byte("[STARTING][BACKUP]")
			}
			// mark the backup pass as running so the forced-backup progress
			// dashboard (armed by /force via forceSeq) can stream live log
			// lines and detect completion.
			beginBackupPass()
			for id, server := range servers {
				host, tag, _ := parseServerTag(server) // validity was checked during hive init
				wg.Add(1)
				go actionOPN(host, tag, config, id, &wg)
			}

			// wait till all worker done
			wg.Wait()
			endBackupPass()
		}

		// claim the dirty flag only after every worker finished: a reset at
		// the start of the tick could discard a unifi check-in that landed
		// since the previous commit, leaving that file uncommitted.
		dirty := config.dirty.Swap(false)
		// check files into local git repo. gitCheckIn handles both the
		// dirty-worktree case (commit + push + gc) and the clean-worktree but
		// upstream-configured case (reconcile remote every pass so a previous
		// failed push or upstream drift is corrected), so a single call covers
		// both branches.
		if config.Git.Enable && (dirty || config.Git.Upstream != "") {
			if committed, err := gitCheckIn(config); err != nil {
				// a failed commit or push must never kill the daemon: the next
				// tick retries, and the failure is surfaced on the display engine
				// (and the WebUI dashboard git panel) for the operator.
				// Without an upstream the next tick skips a clear flag, so re-arm
				// it or the uncommitted backup waits for the next change.
				config.dirty.Store(true)
				displayChan <- []byte("[GIT][REPO][CHECKIN][FAIL] " + err.Error())
			} else if committed {
				displayChan <- []byte("[CHANGES-DETECTED][GIT][REPO][CHECKIN][FINISH]")
			}
		}
		if dirty {
			displayChan <- []byte("[CHANGES-DETECTED][UPDATES-DONE][FINISH]")
		}

		// finish
		if config.Debug {
			displayChan <- []byte("[FINISH][BACKUP][ALL]")
		}

		// exit if not in daemon mode
		if !config.Daemon {
			// In one-shot mode the httpd, syslog, and unifi goroutines are
			// not armed, so no producer keeps sending to displayChan. The
			// channel is intentionally not closed (a close would race with
			// any lingering send from a unifi goroutine that was armed
			// before the one-shot gate). Every line queued above must still
			// reach stdout before the process exits, so wait for the display
			// engine to drain them; the engine goroutine ends with the
			// process.
			flushDisplay()
			return nil
		}
		<-updateOPN
	}
}

// splitTargets splits a comma-separated target list, trims each member and
// drops empty entries so stray whitespace or a trailing comma never produces
// an unusable member.
func splitTargets(v string) []string {
	var out []string
	for _, m := range strings.Split(v, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}
