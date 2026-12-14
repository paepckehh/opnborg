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
//   - awaitNetGate holds the httpd/rsyslog bind paths and every backup
//     pass until the configured DNS-name fetch targets (OPN_TARGETS /
//     OPN_MASTER entries that are not raw ip literals) resolve. The first
//     probe runs immediately; while resolution is still broken the failure
//     is logged and re-probed every netProbeEvery seconds, so no listener
//     is bound onto a half-initialised network and no pass burns its fetch
//     attempts against a resolver that answers "server misbehaving".
//     The listener gates wait indefinitely; the backup pass gate gives up
//     after netGateMaxWait so a permanently misconfigured target name can
//     never wedge the pass (the members then soft-fail as before).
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
	// netGateMaxWait bounds the backup pass gate: a pass is held at most
	// this long while the resolver is still booting up.
	netGateMaxWait = 5 * time.Minute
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
// still-broken probe. It returns false only when maxWait is exceeded while
// resolution is still broken (maxWait == 0 waits indefinitely) and true
// when the gate passed or no DNS names are configured (no gate, the caller
// proceeds immediately). While the listener gates hold, the caller has not
// bound its network listener yet, so a boot-time init without network
// resources never wedges the daemon - the listener comes up the moment the
// resolver answers.
func awaitNetGate(config *OPNCall, service string, maxWait time.Duration) bool {
	return awaitNetGateHosts(netDNSGateHosts(config), service, maxWait)
}

// netGateName returns the gate host list for a single bare host name: nil
// for a raw ip literal, which never needs the resolver.
func netGateName(host string) []string {
	if netDNSName(host) {
		return []string{host}
	}
	return nil
}

// awaitNetGateHosts is the gate over an explicit host list (see awaitNetGate).
func awaitNetGateHosts(hosts []string, service string, maxWait time.Duration) bool {
	if len(hosts) == 0 {
		return true
	}
	for probes := 1; ; probes++ {
		broken := netGateProbe(hosts)
		if broken == "" {
			if probes > 1 {
				displayChan <- []byte("[NET][DNS][GATE][READY][" + service + "] dns resolution of configured fetch targets recovered after " +
					strconv.Itoa(probes) + " probes")
			}
			return true
		}
		displayChan <- []byte("[NET][DNS][GATE][WAIT][" + service + "] dns resolution of configured fetch targets still broken: " +
			broken + ", re-probing in " + netProbeEvery.String())
		if maxWait > 0 && time.Duration(probes)*netProbeEvery >= maxWait {
			displayChan <- []byte("[NET][DNS][GATE][TIMEOUT][" + service + "] dns resolution of configured fetch targets still broken after " +
				maxWait.String() + ": " + broken + ", proceeding anyway")
			return false
		}
		time.Sleep(netProbeEvery)
	}
}

// netGateProbe resolves every gate host once and returns the first broken
// one with its error, or "" when all resolve.
func netGateProbe(hosts []string) string {
	for _, host := range hosts {
		ctx, cancel := context.WithTimeout(context.Background(), netProbeTimeout)
		err := netLookupHost(ctx, host)
		cancel()
		if err != nil {
			return host + ": " + err.Error()
		}
	}
	return ""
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
