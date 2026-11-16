package opnborg

import (
	"crypto/sha256"
	"time"

	"paepcke.de/uniex"
)

// global
const _uniEx = "unifi-export"

// unfi Asset Inventory Export Server
func srvUnifiExport(config *OPNCall) {

	// info
	displayChan <- []byte("[UNIFI][EXPORT][SERVER][START][MONGODB-URI] " + config.Unifi.Export.URI.String())
	c := &uniex.Config{
		MongoDB: config.Unifi.Export.URI.String(),
		Format:  config.Unifi.Export.Format,
		Scope:   "client",
	}
	// loop forever
	for {
		// start notice
		displayChan <- []byte("[UNIFI][EXPORT][START]")

		// fetch and calc checksum
		data, err := c.Export()
		if err != nil {
			displayChan <- []byte("[UNIFI][EXPORT][FAIL] " + err.Error())
			// wait for the next trigger before retrying; without this a
			// persistent MongoDB failure would busy-loop at full speed.
			<-updateUnifiExport
			continue
		}
		sum := sha256.Sum256(data)

		// fetch and check unifi file into storage
		if err = unifiExportCheckIn(config, data, sum); err != nil {
			displayChan <- []byte("[UNIFI][EXPORT][FAIL:DATA-STORE-CHECKIN] " + err.Error())
		}

		// end notice
		displayChan <- []byte("[UNIFI][EXPORT][END]")

		// wait for next round trigger
		<-updateUnifiExport
	}
}

// unifiExportCheckIn stores a freshly exported inventory file and flags the git
// worktree dirty so the main loop commits it. The dirty flag is what makes a
// store WITHOUT an upstream configured commit the refreshed export at all: the
// main loop only runs the git pass when something was checked in (or an
// upstream is configured), and every sibling check-in path
// (srvUnifiBackup / srvUnifiWatch / actionOPN) sets it for the same reason.
func unifiExportCheckIn(config *OPNCall, data []byte, sum [32]byte) error {
	if err := checkIntoStore(config, _uniEx, config.Unifi.Export.Format, data, time.Now(), sum); err != nil {
		return err
	}
	config.dirty.Store(true)
	return nil
}
