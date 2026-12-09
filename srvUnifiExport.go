package opnborg

import (
	"crypto/sha256"
	"net/url"
	"strings"
	"time"

	"paepcke.de/uniex"
)

// global
const _uniEx = "unifi-export"

// unfi Asset Inventory Export Server
func srvUnifiExport(config *OPNCall) {

	// info
	displayChan <- []byte("[UNIFI][EXPORT][SERVER][START][MONGODB-URI] " + redactURLCredentials(config.Unifi.Export.URI))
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
			displayChan <- []byte("[UNIFI][EXPORT][FAIL] " + redactMongoError(err.Error(), config.Unifi.Export.URI))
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

// redactMongoError removes the connection string and its password from a
// driver error before it reaches the display engine, because those lines are
// served to unauthenticated sessions on /progress and sent to syslog.
func redactMongoError(msg string, uri *url.URL) string {
	if uri == nil {
		return msg
	}
	out := strings.ReplaceAll(msg, uri.String(), "<mongodb-uri>")
	if pass, ok := uri.User.Password(); ok && pass != "" {
		out = strings.ReplaceAll(out, pass, "<redacted>")
	}
	return out
}
