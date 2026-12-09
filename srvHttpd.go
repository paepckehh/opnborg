package opnborg

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// httpd spinup the http internal web server
func startWeb(c *OPNCall) {

	// capture the live config handle for the WebUI render path (the dashboard
	// gathers backup folder + git state on every render and needs the storage
	// path / git settings).
	_cfg = c

	// create store structure
	if err := os.MkdirAll(c.Path, 0770); err != nil {
		displayChan <- []byte("[HTTPD-SRV][FATAL][FAIL:UNABLE-TO-CREATE-FILE-STORAGE] " + err.Error())
		fmt.Println(err)
		return
	}

	// change thread into store-root
	if err := os.Chdir(c.Path); err != nil {
		displayChan <- []byte("[HTTPD-SRV][FATAL][FAIL:UNABLE-TO-CHDIR-STORE-ROOT] " + err.Error())
		fmt.Println(err)
		return
	}

	// Wait until the configured DNS-name fetch targets resolve before the
	// first bind (see netgate.go): at init not every network resource
	// (interface, ip, socket, resolver) may be declared yet, and binding onto
	// a half-initialised network wedges or drops the WebUI. The gate probes
	// every netProbeEvery seconds and logs while resolution is still broken;
	// backup passes meanwhile keep soft-failing on their own timeouts.
	awaitNetGate(c, "HTTPD")

	// get listener, bind ports. A failing bind (listen ip not declared on any
	// interface yet, TLS material not mounted yet) soft-fails and retries on
	// the same cadence instead of dropping the httpd for good (netgate.go).
	listener := listenRetry("HTTPD-SRV", func() (net.Listener, error) { return getHTTPTLS(c) })

	// setup mux
	mux := http.NewServeMux()

	// handler
	mux.Handle("/", addSecurityHeader(getIndexHandler()))
	mux.Handle("/config", addSecurityHeader(getConfigDashboardHandler()))
	mux.Handle("/audit", addSecurityHeader(getAuditHandler()))
	mux.Handle("/progress", addSecurityHeader(getProgressHandler()))
	mux.Handle("/files/", addSecurityHeader(requireAdminFiles(http.StripPrefix("/files/", http.FileServer(http.Dir(c.Path))))))
	mux.Handle("/force", getForceHandler())
	mux.Handle("/approve", requireAdmin(getApproveHandler()))
	mux.Handle("/approve-all", requireAdmin(getApproveAllHandler()))
	mux.Handle("/auth/login", getLoginHandler())
	mux.Handle("/auth/logout", getLogoutHandler())
	mux.Handle("/auth/state", getAuthStateHandler())
	mux.Handle("/auth-hash", getAuthHashHandler())
	mux.Handle("/favicon.ico", getFavIconHandler())

	// httpsrv. Header-read and idle timeouts bound slow/malicious clients so
	// a Slowloris-style connection can never pin the daemon's file descriptors.
	httpsrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// info
	displayChan <- []byte("[HTTPD-SRV][SPIN-UP-SERVER] " + c.Httpd.Server)

	// serve requestes, print err after httpd crash
	fmt.Println(httpsrv.Serve(listener))
}
