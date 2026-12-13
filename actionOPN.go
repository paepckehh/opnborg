package opnborg

import (
	"crypto/sha256"
	"sync"
	"time"
)

// actionOPN, perform individual server backup
func actionOPN(server, tag string, config *OPNCall, id int, wg *sync.WaitGroup) {

	// setup
	defer wg.Done()
	var err error
	if config.Debug {
		displayChan <- []byte("[BACKUP][START][SERVER] " + server)
	}

	// timestamp
	ts := time.Now()

	// get current opn config via xml
	fetchFail, degraded, notice := false, false, ""
	opn := new(Opnsense)
	serverXML := []byte(nil)
	if config.Sync.Enable || config.RSysLog.Enable {
		if opn, serverXML, err = fetchOPN(server, config); err != nil {
			displayChan <- []byte("[XML][FAIL]" + err.Error())
			degraded = true
			fetchFail = true
		}
	}

	// check for pending BorgSYNC Orchestrator Tasks
	if config.Sync.validConf && server != config.Sync.Master && !fetchFail {
		if err = checkInstallPKG(server, config, opn); err != nil {
			displayChan <- []byte("[SYNC][PKG][FAIL]" + err.Error())
			degraded = true
			notice = "[SYNC][PKG][INSTALL-FAIL] " + err.Error()
		}
	}

	// check for pending BorgOPS Operations Tasks
	if config.RSysLog.Enable && !fetchFail {
		if err = checkRSysLogConfig(server, config, opn); err != nil {
			notice = "[RSYSLOG][CLIENT-CONF][FAIL]" + err.Error()
			displayChan <- []byte(notice)
			degraded = true
		}
	}

	// fetch current XML backup from server. When the sync/syslog pre-checks
	// already pulled the config above, reuse that payload instead of issuing
	// a second download of the same document.
	// A failed pre-fetch already ran the full retry cycle: do not double the
	// download budget for a down appliance.
	if fetchFail {
		displayChan <- []byte("[BACKUP][ERROR][FAIL:UNABLE-TO-FETCH-XML] " + server)
		setOPNStatus(config, server, tag, notice, id, ts, degraded, false)
		return
	}
	if serverXML == nil {
		if serverXML, err = fetchXML(server, config); err != nil {
			displayChan <- []byte("[BACKUP][ERROR][FAIL:UNABLE-TO-FETCH-XML] " + server + err.Error())
			setOPNStatus(config, server, tag, notice, id, ts, degraded, false)
			return
		}
	}

	// check for changes
	sum := sha256.Sum256(serverXML)
	last := lastSum(config, server)
	if sum == last {
		// This is the per-member terminal line of an unchanged pass: the
		// forced-backup dashboard counts it to advance "servers done", so it
		// must be emitted at default verbosity.
		displayChan <- []byte("[BACKUP][SERVER][NO-CHANGE] " + server)
		setOPNStatus(config, server, tag, notice, id, ts, degraded, true)
		return
	}

	// set git global (atomic) worktree state tracker
	if config.Git.Enable {
		config.dirty.Store(true)
	}

	// check xml file into storage
	if err = checkIntoStore(config, server, "xml", serverXML, ts, sum); err != nil {
		displayChan <- []byte("[BACKUP][ERROR][FAIL:XML-STORE-CHECKIN] " + err.Error())
		setOPNStatus(config, server, tag, notice, id, ts, degraded, false)
		return
	}
	displayChan <- []byte("[BACKUP][OK][SUCCESS:XML-STORE-CHECKIN-OF-MODIFIED-XML]")
	setOPNStatus(config, server, tag, notice, id, ts, degraded, true)
}
