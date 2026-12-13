package opnborg

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// Network init gate. At boot (init) not every network resource may be
// declared yet: interfaces, ip addresses, sockets and the resolver can
// all lag behind the daemon start. Two guards keep the listener paths
// soft-failing and auto-recovering instead of wedging:
//
//   - awaitNetGate holds the httpd/rsyslog bind paths until the configured
//     DNS-name fetch targets (OPN_TARGETS / OPN_MASTER entries that are not
//     raw ip literals) resolve. The first probe runs immediately; while
//     resolution is still broken the failure is logged and re-probed every
//     netProbeEvery seconds, so no listener is bound onto a
//     half-initialised network.
//   - listenRetry keeps re-trying a failed bind (listen ip not declared on
//     any interface yet, TLS material not mounted yet) on the same
//     cadence, logging while still broken, instead of dropping the
//     listener goroutine for good.
//
// The backup fetch path itself is soft-fail by construction: every API
// client carries a per-attempt timeout (opnClient), transient stream faults
// are retried on a fresh connection (fetchXML) and a failed pass only marks
// the member FAIL and auto-recovers on the next tick.

var (
	// netProbeEvery is the network gate/bind-retry cadence (10 seconds).
	netProbeEvery = 10 * time.Second
	// netProbeTimeout bounds a single DNS gate probe lookup.
	netProbeTimeout = 5 * time.Second
)

// netLookupHost resolves a hostname against the system resolver. Swapped
// out in tests so the gate never depends on live resolver state.
var netLookupHost = func(ctx context.Context, host string) error {
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return err
	}
	if len(addrs) == 0 {
		return errors.New("no addresses returned")
	}
	return nil
}

// netDNSName reports whether host is a resolver name (i.e. not a raw ip
// literal, v4 or v6).
func netDNSName(host string) bool {
	return host != "" && net.ParseIP(host) == nil
}

// netTargetHost normalises one fetch-target entry ("host[:port][#tag]") to
// its bare host. ok is false for malformed entries, which the caller drops
// silently because srv() already surfaced those as configuration errors.
func netTargetHost(target string) (host string, ok bool) {
	server, _, ok := parseServerTag(target)
	if !ok {
		return "", false
	}
	if h, _, err := net.SplitHostPort(server); err == nil {
		server = h
	} else {
		// a bracketed IPv6 literal without a port is a literal, not a name
		server = strings.TrimSuffix(strings.TrimPrefix(server, "["), "]")
	}
	return server, true
}

// netDNSGateHosts collects every configured DNS-name fetch target: the
// comma-separated OPN_TARGETS list plus, when sync is enabled, the
// OPN_MASTER source. Raw ip literals never gate the binds (they resolve
// without a working resolver), malformed entries are dropped and duplicates
// collapse. The result order is deterministic: targets order first, then
// the master.
func netDNSGateHosts(config *OPNCall) []string {
	var hosts []string
	seen := map[string]bool{}
	add := func(target string) {
		host, ok := netTargetHost(target)
		if !ok || !netDNSName(host) || seen[host] {
			return
		}
		seen[host] = true
		hosts = append(hosts, host)
	}
	for target := range strings.SplitSeq(config.Targets, ",") {
		add(target)
	}
	if config.Sync.Enable {
		add(config.Sync.Master)
	}
	return hosts
}

// awaitNetGate blocks until every configured DNS-name fetch target
// resolves, probing every netProbeEvery seconds and logging on every
// still-broken probe. It returns the number of probes run (0 when no DNS
// names are configured: no gate, the caller binds immediately). While the
// gate holds, the caller has not bound its network listener yet, so a
// boot-time init without network resources never wedges the daemon - the
// fetch passes keep soft-failing and auto-recovering on their own timeouts
// and the WebUI comes up the moment the resolver answers.
func awaitNetGate(config *OPNCall, service string) int {
	hosts := netDNSGateHosts(config)
	if len(hosts) == 0 {
		return 0
	}
	probes := 0
	for {
		probes++
		broken := ""
		for _, host := range hosts {
			ctx, cancel := context.WithTimeout(context.Background(), netProbeTimeout)
			err := netLookupHost(ctx, host)
			cancel()
			if err != nil {
				broken = host + ": " + err.Error()
				break
			}
		}
		if broken == "" {
			if probes > 1 {
				displayChan <- []byte("[NET][DNS][GATE][READY][" + service + "] dns resolution of configured fetch targets recovered after " +
					strconv.Itoa(probes) + " probes")
			}
			return probes
		}
		displayChan <- []byte("[NET][DNS][GATE][WAIT][" + service + "] dns resolution of configured fetch targets still broken: " +
			broken + ", re-probing in " + netProbeEvery.String())
		time.Sleep(netProbeEvery)
	}
}

// listenRetry binds via bind and soft-recovers: while the bind keeps
// erroring the failure is logged and re-tried every netProbeEvery seconds
// instead of dropping the listener goroutine for good, so the daemon
// auto-recovers its listener the moment the bind can succeed. The first
// successful bind after a failure is announced too.
func listenRetry(service string, bind func() (net.Listener, error)) net.Listener {
	for attempt := 1; ; attempt++ {
		listener, err := bind()
		if err == nil {
			if attempt > 1 {
				displayChan <- []byte("[" + service + "][BIND][READY] listen bind recovered after " +
					strconv.Itoa(attempt) + " attempts")
			}
			return listener
		}
		displayChan <- []byte("[" + service + "][BIND][FAIL] " + err.Error() +
			" [ATTEMPT] " + strconv.Itoa(attempt) + ", retrying in " + netProbeEvery.String())
		time.Sleep(netProbeEvery)
	}
}
