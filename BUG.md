# opnborg Bug Hunt Report

- **Date:** 2026-12-09
- **Commit audited:** `de6a3fd` ("Fix WebUI listener never binding when httpd TLS is not configured")
- **Scope:** whole module — root package `opnborg` (~37 files, ~23k lines) plus `cmd/opnborg`
- **Instruction:** report only. No code was modified for this hunt; BUG.md is the sole artifact.
- **Verification pass (same day):** every finding below was re-checked item by item against
  the code at `de6a3fd` (plus the Go 1.27 standard library for F9). Verdicts and corrections
  are recorded inline and summarised in *Verification Pass Results*. Two findings were corrected
  (F4 arithmetic/escape hatches, F9 reclassified as a false positive), two refinements added
  (F3 reachability, F11 scope), and one proposed fix flagged as deadlock-prone (F6).
- **Marker convention:** every detailed finding carries a `[GLM verify]` blockquote marker
  stating the verification verdict (REAL / UNREACHABLE / PARTIALLY REAL / FALSE POSITIVE)
  plus its regression/side-effect note. These markers are the per-finding index of the
  *Verification Pass Results* table at the bottom.

## Methodology & Baseline

1. **Clean baseline established first:**
   - `go build ./...` — pass
   - `go vet ./...` — pass
   - `go test -count=1 -timeout 300s ./...` — pass (72 s)
   - `CGO_ENABLED=1 go test -race -count=1 -timeout 600s .` — pass (80.8 s)
2. **Category-based review** across six lenses: nil-safety, resource lifecycle, error
   handling/logic, concurrency, security/network, and UI/render correctness. A
   read-only sub-agent sweep covered resource lifecycle; the remaining categories were
   audited inline with targeted greps and focused reads.
3. **Every finding was verified** by reading the actual code path (reachability,
   locking, call sites). Each is labelled **VERIFIED** (code path proven) or
   **SUSPECTED** (plausible, not proven reachable).
4. Severity scale used below: `crash` > `data-corruption` > `security` > `logic` >
   `leak/perf` > `cosmetic`.

**Headline:** the codebase is in good shape — the race suite is green, the approval-ledger
defences are layered and tested, every HTTP response body is closed, every go-git iterator
is closed, and the UI escapes nearly every interpolated value. Nothing crash- or
data-corruption-class was found. The findings below are mostly leak/perf hygiene,
robustness notes, and design decisions worth documenting.

## Findings Summary

| # | Area | Finding | Severity | Status |
|---|------|---------|----------|--------|
| F1 | transport.go | `installPKG` request lacks `Connection: close`; idle TLS conn + read-loop goroutine linger per call | leak/perf | CONFIRMED REAL |
| F2 | ollama.go | Non-200 response bodies not drained before return; keep-alive pool churn on `http.DefaultClient` | leak/perf | CONFIRMED REAL |
| F3 | auth.go | `refHash` can remain nil when state was armed outside `authInit` and `decodeHashHalf` fails — all logins then fail silently (no panic) | logic (robustness) | CONFIRMED REAL, but currently unreachable (even the test helper arms `refHash`) |
| F4 | auth.go | Global lockout shared across all sessions; cap allows a ~121-day single lockout, ~243 days cumulative after 21 failures | design / DoS lever | CONFIRMED REAL (arithmetic corrected; escape-hatch claims corrected) |
| F5 | srvHttpd.go:53 | `/progress` is open (monitoring-mode) and streams raw daemon log lines to any client | security (info disclosure, low) | CONFIRMED REAL (regression risk, not a present leak) |
| F6 | srv.go:37 | `display.Add(1)` has no matching `Wait` anywhere; `Done` fires in `startLog` — dead bookkeeping | cosmetic | CONFIRMED REAL — proposed `display.Wait()` fix would **deadlock** (channel is never closed) |
| F7 | transport.go:233 | `fetchXMLAttempt` carries an unused `server` parameter (gopls diagnostic) | cosmetic | CONFIRMED REAL |
| F8 | audit.go:207 | Inefficient `WriteString` concatenation (gopls diagnostic) | cosmetic | CONFIRMED REAL |
| F9 | store.go:78 | `os.Rename` over an existing `current.<ext>` target fails on Windows (fine on POSIX) | portability note | **FALSE POSITIVE** — Go's `os.Rename` on Windows uses `MoveFileEx(MOVEFILE_REPLACE_EXISTING)` |
| F10 | setup.go / srv.go:45 | In one-shot mode `sleep` stays `"0"`, echoed in the daemon banner only | cosmetic | CONFIRMED REAL (never user-visible) |
| F11 | transport.go | `getFirmwareVersion` / `installPKG` construct a fresh `http.Client`+`Transport` per call | leak/perf (minor) | PARTIALLY REAL — allocation churn only; the lingering-conn issue is `installPKG` (=F1); `getFirmwareVersion` already sends `Connection: close` |
| F12 | auth-http.go:218 | Session cookie `Secure` flag is tied to `Httpd.CAcert` being set | design note | CONFIRMED REAL (by design) |

---

## Detailed Findings

### F1 — `installPKG` leaks idle TLS connections (transport.go:126-143) — VERIFIED, leak/perf

> **[GLM verify] REAL — fix safe.** Confirmed `installPKG` bypasses `getRequest` (no `Close: true`); custom transport pools the idle conn until the appliance closes it. `req.Close = true` matches the codebase-wide no-pooling policy; no test regresses.

**Code:** the backup-fetch path (`getRequest` in transport.go) sets `req.Close = true`
precisely so the transport never pools an OPNsense API stream. `installPKG` builds its
POST with plain `http.NewRequest` (no `Close: true`) and uses the per-call client from
`opnClient`, which is then abandoned.

**Why it matters:** without `Connection: close`, each plugin install leaves an idle
TLS connection plus its transport `readLoop` goroutine alive until GC. On a fleet with
many plugin installs this is a slow, bounded leak per call site.

**Reachability:** `checkInstallPKG` → `installPKG` per missing package on every non-master
host, every pass. Real, but low-rate.

**Verification pass:** confirmed — `installPKG` (transport.go:126-133) builds its POST with
plain `http.NewRequest` and never sets `Close`, unlike every other OPNsense API request which
goes through `getRequest` (transport.go:428, `Close: true`). `opnClient` builds a custom
`http.Transport` with `IdleConnTimeout` unset (zero = no idle timeout for custom transports),
so a pooled conn from an install call lingers until the appliance closes it, readLoop
goroutine included. **Fix side-effect check:** `req.Close = true` is safe and consistent with
the codebase-wide "never pool OPNsense API streams" policy; the POST body is tiny and the
12 s post-install sleep is unaffected. `defer client.CloseIdleConnections()` is also safe but
must run after the body is fully read (it does — `io.ReadAll` completes before return).

**Fix (one line):** `req.Close = true` in `installPKG`, or
`defer client.CloseIdleConnections()` after the round trip.

---

### F2 — Non-200 bodies not drained in Ollama/OpenAI calls (ollama.go:292-296, 365-369, 480-484, 585-589) — VERIFIED, leak/perf

> **[GLM verify] REAL — fix safe with bounded drain.** All four sites confirmed; health probes really fire per `/config` render (config-dashboard.go:158,193). Use `io.Copy(io.Discard, io.LimitReader(...))` so a large error page cannot re-introduce latency.

**Code:** four call sites (Ollama generate + health, OpenAI chat/completions + health)
read/close the body on non-200 status without draining it first.

**Why it matters:** an undrained body forces the transport to discard and close the
connection instead of returning it to the pool. These requests run on
`http.DefaultClient`, and the health checks fire on **every `/config` dashboard render** —
so a persistently failing backend causes pool churn and re-handshakes rather than a
leak. Bounded, but it degrades exactly when the operator is already troubleshooting.

**Fix:** `io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))` (or `io.Copy(io.Discard, resp.Body)`) before `Close` on the non-200 paths.

**Verification pass:** confirmed at all four sites (ollama.go:292-296 generate, 365-369
OpenAI generate, 480-484 Ollama health, 585-589 OpenAI health); the health probes really do
run on every `/config` render (config-dashboard.go:158, 193). Prefer the `LimitReader`-bounded
drain: a persistently failing backend can answer with a large HTML error page, and an
unbounded drain would re-introduce the very latency the 3 s health timeout exists to bound.
**Fix side-effect check:** draining only affects connection reuse, not response semantics —
no behavioural change on any path, no test pins the non-200 bodies.

---

### F3 — `refHash` nil fallback can silently fail every login (auth.go:246-252, 286) — VERIFIED, logic/robustness

> **[GLM verify] REAL trap, currently UNREACHABLE.** `authInit` arms `refHash` or disables auth; even `armTestAuth` arms `refHash` directly — the fallback branch is dead today. Hardening fix regresses nothing; the in-code "e.g. a test helper" comment is stale.

**Code:**

```go
salt, refHash := auth.salt, auth.refHash
if refHash == nil && auth.hash != "" {
    // State was armed outside authInit (e.g. a test helper): ...
    refHash, _ = decodeHashHalf(auth.hash)
}
```

If `decodeHashHalf` fails, `refHash` stays nil, and the later
`subtle.ConstantTimeCompare(candidate, refHash)` returns 0 (it treats nil as a zero-length
slice — no panic). Every login attempt then fails, and the failure counter climbs toward
the doubling lockout, with no diagnostic distinguishing "wrong password" from "credential
state corrupted".

**Reachability:** only via the test-helper arming path; `authInit` validates the hash
before arming, so production cannot reach this. Still, the silent branch is a trap for
future code that arms auth state differently.

**Verification pass:** the trap is real but currently *doubly* unreachable — `authInit`
(auth.go:119-141) either sets `refHash` or disables auth entirely, and even the test helper
`armTestAuth` (littlehelper_test.go:8120-8130) arms `refHash` directly alongside `hash`.
`grep` confirms `auth.enabled = true` is set in exactly two places (authInit and
armTestAuth), both of which populate `refHash`. The in-code comment "State was armed outside
authInit (e.g. a test helper)" is therefore stale. **Fix side-effect check:** refusing with
an explicit logged error changes behaviour only in a state no current caller can produce —
no test regresses. If implemented, also refresh the stale comment (or delete the dead
fallback branch outright).

**Fix:** after the fallback decode, if `refHash == nil`, log `[AUTH][ERROR]` and refuse
with an explicit "credential state invalid" error instead of falling through to compare-against-nil.

---

### F4 — Global lockout: shared across sessions, cap allows ~121-day lockout (auth.go:321-327) — VERIFIED (design decision), security/design

> **[GLM verify] REAL (design) — report arithmetic CORRECTED.** Max single lockout is `10<<20` = 10,485,760 s ≈ 121.4 d (not 127 d); cumulative after 21 failures ≈ 242.7 d (not ~121 d). No signal handling exists, so `kill -HUP` is not an escape; the 6 h idle reset clears `fails` only, never an armed `lockUntil`. Capping backoff is a security trade-off, not a bug fix.

**Code:** failed logins bump a process-global counter; each failure doubles the wait
(10 s → 20 s → 40 s …), capped at a shift of 20 → last step ≈ 10,995,116 s ≈ 127 days
(cumulative ~121 days for ~21 consecutive failures). The counter is shared across **all**
sessions and IPs.

**Why it matters:**
- *DoS lever:* any unauthenticated client can walk the counter up and lock the legitimate
  admin out for hours/days. This is a documented, accepted trade-off (brute-force
  protection beats availability here), but operators should know.
- *Accidental lockout:* the 6 h idle reset and daemon restart are the only escapes.

**Fix / recommendation:** none required — but document the operator escape hatch
(`kill -HUP`/restart clears it) in the README, and consider capping the backoff at, say,
1 h so a misbehaving operator typing their password wrong 21 times cannot bury themselves.

**Verification pass — arithmetic and escape-hatch corrections (the design finding itself
stands):**
- `_authBaseWaitSeconds = 10` (auth.go:58) and `shift = min(fails-1, 20)` (auth.go:325), so
  the **largest single lockout is `10 << 20` = 10,485,760 s ≈ 121.4 days** — not
  10,995,116 s ≈ 127 days as originally written.
- The **cumulative** locked time after 21 consecutive failures is the geometric sum
  `10 * (2^21 − 1)` = 20,971,510 s ≈ **242.7 days** — the original "~121 days cumulative"
  conflated the last step with the sum. The DoS picture is therefore *worse* than reported,
  not better.
- The **6 h idle reset does not unlock an active long lockout**: it clears `auth.fails`
  only (auth.go:243-245); `auth.lockUntil` is checked *before* it (auth.go:238) and is only
  cleared by a successful login (auth.go:305) or `authInit`/restart (auth.go:112). For any
  lockout longer than the idle window, the only escapes are waiting it out or restarting
  the daemon.
- **`kill -HUP` is not an escape hatch**: the codebase has no signal handling at all
  (`signal.Notify`/`SIGHUP` appear nowhere), so HUP's default action *kills* the process.
  A supervisor restart clears the in-memory state; document it as "restart the daemon",
  not "kill -HUP".
- Capping the backoff at ~1 h remains a legitimate option but is a **security trade-off**
  (it gives a brute-forcer a guaranteed retry slot every hour) — decide deliberately,
  not as a bug fix.

---

### F5 — `/progress` streams raw daemon log lines to unauthenticated clients (srvHttpd.go:53) — VERIFIED, security (low)

> **[GLM verify] REAL (regression risk, not a present leak).** Handler confirmed open (progress.go:132-171), `appendProgress` does no sanitisation. Mongo-credential shape is already test-pinned. Do NOT casually admin-gate `/progress`: it breaks monitoring UX and 4 existing unauthenticated tests.

**Code:** `mux.Handle("/progress", addSecurityHeader(getProgressHandler()))` — open by
design (documented in AGENTS.md). The handler streams the 512-line ring buffer of raw
`displayChan` output.

**Why it matters:** display lines embed hostnames, store paths, and error strings. The
WebUI is explicitly monitoring-open, and the Mongo URI is redacted where it appears, but
arbitrary future log lines could carry secrets into this open stream. Today's content is
considered acceptable; the *risk* is regression-by-addition, not a present leak.

**Fix / recommendation:** keep as-is, but (a) treat "no secrets in display lines" as a
review rule for anything new that logs to `displayChan`, or (b) gate `/progress` behind
`requireAdminFiles` if the operator base ever shrinks. A cheap middle ground: sanitize
known secret shapes (URI credentials, keypins) in `appendProgress`.

**Verification pass:** confirmed — the handler (progress.go:132-171) serves the raw ring
buffer with no auth wrapper and `appendProgress` (progress.go:61-83) does no sanitisation.
Two mitigating/aggravating facts found during verification:
- *Mitigating:* `TestUnifiExportNeverExposesMongoCredentials`
  (littlehelper_test.go:1715) already pins that Mongo credentials are redacted on the
  display path (stdout, syslog, and `/progress`), so the highest-risk secret shape is
  regression-guarded today.
- *Aggravating (for option b):* gating `/progress` behind admin is **not** a free change —
  the monitoring-mode UX depends on the open progress dashboard, and existing tests hit
  `/progress` unauthenticated (littlehelper_test.go:3539, 3568, 3591, 7990). Option (a)
  (review rule) or sanitisation in `appendProgress` are the low-regression choices;
  sanitisation must not touch the `[BACKUP]`/`[UNIFI]` log tags pinned by
  `TestProgressDashboardStatsContract`.

---

### F6 — Dead `display` WaitGroup bookkeeping (srv.go:37, littlehelper.go:109) — VERIFIED, cosmetic

> **[GLM verify] REAL — proposed `display.Wait()` fix would DEADLOCK.** `close(displayChan)` exists nowhere, so `Done` never fires and any `Wait` blocks forever. Only "delete the WaitGroup" is safe. AGENTS.md one-shot description is stale.

**Code:** `srv()` calls `display.Add(1)`; `startLog` calls `display.Done()` when it exits;
no `Wait` exists anywhere (`grep -rn "display.Wait"` → 0 hits). In one-shot mode the
engine is closed and drained without joining the goroutine.

**Why it matters:** none at runtime; it is misleading bookkeeping that suggests a join
guarantee which does not exist.

**Fix:** either add a `display.Wait()` where the process actually needs the log engine to
flush (one-shot shutdown would benefit), or drop the WaitGroup.

**Verification pass — the `display.Wait()` fix option DEADLOCKS:** `display.Done()` fires
only when `startLog`'s `range displayChan` loop exits, which requires the channel to be
closed — but `close(displayChan)` appears **nowhere** in the codebase. One-shot mode
deliberately never closes it (srv.go:246-253: "The channel is intentionally not closed …
the process exit terminates the startLog goroutine naturally"). Adding `display.Wait()` to
the one-shot shutdown path would therefore block forever (the goroutine never exits, `Done`
never fires) and hang the process at exit. **Only the "drop the WaitGroup" option is
safe.** (Side note: AGENTS.md still describes the old "close `displayChan`, wait" behaviour
for one-shot mode — stale doc, worth correcting alongside the code change.)

---

### F7 — Unused `server` parameter (transport.go:233) — VERIFIED, cosmetic

> **[GLM verify] REAL.** gopls `unusedparams` diagnostic reproduces on the current toolchain; drop the param (or use it in the per-attempt diagnosis lines).

`fetchXMLAttempt` carries a `server` argument that is not used in the body (gopls
diagnostic). Remove the parameter or log it in the per-attempt diagnosis lines (where it
would genuinely help operators correlate retries with hosts).

---

### F8 — Inefficient `WriteString` concatenation (audit.go:207) — VERIFIED, cosmetic

> **[GLM verify] REAL.** gopls `writestring` diagnostic reproduces on the current toolchain; split into separate `WriteString` calls or build with `strings.Builder`.

gopls flags string concatenation inside `WriteString` on the audit page render path.
Build with `[]byte`/`strings.Builder` or pass the parts as separate `WriteString` calls.
Render-path only, once per page load — no perf impact today.

---

### F9 — `os.Rename` over existing target is POSIX-atomic, not Windows-portable (store.go:78) — **FALSE POSITIVE (verification pass)**

> **[GLM verify] FALSE POSITIVE — finding withdrawn.** Go's `os.Rename` on Windows is `MoveFileEx(…, MOVEFILE_REPLACE_EXISTING)` (GOROOT 1.27.4) and Go opens files with `FILE_SHARE_DELETE`; overwrite works. Same-directory temp rules out cross-volume rename. Not a bug.

`checkIntoStore` rotates `current.<ext>` via `os.Rename`, which atomically replaces an
existing target on POSIX but fails on Windows. The project targets FreeBSD/Linux
(`CGO_ENABLED=0` cross-builds include windows/amd64 via goreleaser, though the daemon is
not Windows-oriented). **No action needed** unless Windows becomes a supported runtime;
if it does, delete-then-rename or `MOVEFILE_REPLACE_EXISTING` semantics would be required.

**Verification pass — the premise is wrong for the Go toolchain this project builds with:**
Go's `os.Rename` on Windows is implemented as
`MoveFileEx(from, to, MOVEFILE_REPLACE_EXISTING)`
(verified in GOROOT 1.27.4: `internal/syscall/windows/syscall_windows.go:357-367`, reached
via `os/file_windows.go:263`), so an existing target **is** replaced. Go also opens files
with `FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE`
(`internal/syscall/windows/at_windows.go:156`), so even a `current.xml` handle held open by
the httpd file server does not block the replace. `writeAtomic` keeps temp and target in
the same directory tree, so the cross-volume failure mode does not apply either. The
residual Windows caveats (symlink privileges for the `CONFIG-CURRENT`/`CONFIG-LAST`
rotation at store.go:145-152) are a different, pre-existing portability question and were
never what this finding claimed. **Reclassified: not a bug; no action.**

---

### F10 — One-shot mode banner prints `SLEEP:0` (setup.go:429-430, srv.go:45) — VERIFIED, cosmetic

> **[GLM verify] REAL but never user-visible.** `sleep="0"` is only rendered inside the `config.Daemon` banner branch (srv.go:43-46); one-shot mode never shows it. Any fix must not add a new `Setup()` fatal path for one-shot mode.

`sleep` is initialised to `"0"` and only overwritten inside the `config.Daemon` branch.
The `[DAEMON-MODE][SLEEP:...]` suffix is only assembled in daemon mode, so the "0" is
never user-visible today — noted purely so a future refactor that moves the banner does
not regress it. Fix: set `sleep` from `OPN_SLEEP` (or mark it "n/a") outside the daemon
branch.

---

### F11 — Fresh `http.Client`/`Transport` per firmware/install call (transport.go, `getFirmwareVersion`/`installPKG`) — VERIFIED, leak/perf (minor)

> **[GLM verify] PARTIALLY REAL — scope refined.** Only `installPKG` leaks (= F1); `getFirmwareVersion` already sends `Connection: close` via `getRequest`, so it is allocation churn only. Shared-client refactor is not drop-in (`http.Client.Timeout` is per-client); `CloseIdleConnections` per call is the safe fix.

Same family as F1: each call builds a new transport (via `opnClient`) and abandons it.
These run at low frequency (once per host per pass at most), so impact is negligible;
the recommended fix for F1 (`CloseIdleConnections` or shared client) covers this too.

**Verification pass — scope refinement:** the fresh-client-per-call claim is accurate
(transport.go:80, 135), but the *leak* half only applies to `installPKG` (= F1).
`getFirmwareVersion` builds its request through `getRequest`, which sets `Close: true`
(transport.go:428), so its connection is never pooled and nothing lingers after the body
is read — for that call site it is pure per-call allocation churn (negligible at one call
per host per pass). A shared client is **not** a drop-in fix either: `opnClient` takes a
per-call `timeoutSec` and `http.Client.Timeout` is immutable per client, so sharing would
require moving the timeout into per-request contexts. `defer client.CloseIdleConnections()`
per call remains the cheapest correct option and is a no-op for the already-closed
`getFirmwareVersion` path.

---

### F12 — Cookie `Secure` flag tied to httpd TLS (auth-http.go:215-220) — VERIFIED (design), security note

> **[GLM verify] REAL (accepted design) — doc-only.** Confirmed sole `Secure` source (auth-http.go:218-220) used by both cookie sites (126, 148). Doc note should also cover a TLS reverse proxy in front of a plain-HTTP listener.

```go
func authCookieSecure() bool {
    return _cfg != nil && _cfg.Httpd.CAcert != ""
}
```

The session cookie only carries `Secure` when the WebUI listener itself is TLS-terminated.
Rationale is sound (browsers drop `Secure` cookies over plain HTTP, which would break
login on unencrypted LAN access), and the token is otherwise HttpOnly + SameSite=Strict
with a 12 h sliding TTL. **Accepted risk:** over plain-HTTP LAN access the token is
readable by an on-path attacker. Document the recommendation to enable `OPN_HTTPD_CACERT`
whenever the WebUI is reachable beyond localhost.

**Verification pass:** confirmed — `authCookieSecure` (auth-http.go:218-220) is the only
`Secure` source and is used by both cookie write sites (auth-http.go:126 login, 148
logout). One nuance worth adding to the doc note: a TLS-terminating reverse proxy in front
of a plain-HTTP opnborg listener also leaves `Secure` unset (the listener itself has no
`CAcert`), so the recommendation should read "enable `OPN_HTTPD_CACERT`, **or** run behind
a TLS proxy that rewrites the cookie" — documentation only, no code change.

---

## Verified Clean / No Finding (audit coverage)

These were checked and produced **no** finding; listed so the extent of the hunt is auditable:

- **Resource lifecycle:** every successful `Do` is followed by `defer resp.Body.Close()`
  (`fetchXMLAttempt`, dashboard/audit/Ollama/OpenAI call sites, `srvUnifiBackup` all
  three request sites); every go-git `Log` iterator is `defer iter.Close()`; the approval
  DB is a cached singleton opened once from `gitInit`; no un-stopped tickers in
  non-test code.
- **Approval-ledger guards:** the four-layer defence (status partition, path-by-path
  staging skipping `isApprovalDBPath`, `gitLedgerScrubIndex`, `gitLedgerVerifyCommit`)
  is intact; `.gitignore` reconciliation re-appends `.db/` on startup and every check-in;
  regression tests cover each layer.
- **Concurrency:** `hive`/`unifiStatus`/`unifiWatchStatus` mutations are under their
  mutexes; `config.dirty`/`adminEnabled`/`forceSeq` are atomics used per convention;
  `checkIntoStore` never calls `os.Chdir` (safe under parallel workers);
  `sync.WaitGroup` correctly brackets the per-server fan-out in `srv()`; the race suite
  passes the full test tree.
- **Auth hardening:** Argon2id derivation is serialised through a 1-lane semaphore so a
  login burst cannot multiply 64 MiB derivations; lockout is re-checked after the lane;
  comparisons are constant-time; `sanitizeAuthNext` allow-lists redirect targets; the
  `adminEnabled` atomic mirrors session state for the render path.
- **UI/rendering:** `html.EscapeString` on essentially every interpolated value;
  `TestProgressDashboardStatsContract` pins the daemon-log ↔ client stats contract; the
  audit diff budget (`_auditPageDiffBudget`, 4 MiB) is enforced by
  `highlightDiffBudgeted`; `/files/` is never a pass-through (403 without credentials,
  admin-gated with); `net/http`'s `FileServer` neutralises `..` traversal.
- **TLS/fetch robustness:** `fetchXML` retries on fresh TCP+TLS connections with
  `Connection: close`; 4xx API rejections are returned immediately; `getTlsConf` never
  pins TLS-1.3-ignored cipher suites; host-key fingerprint prefix matching is
  case-insensitive.
- **Git hygiene:** `gitCheckIn` chdirs only on the main goroutine; commit author
  sanitisation and fingerprint normalisation are covered by tests.

## Recommended Actions (priority order, post-verification)

1. **F1 — one-liner:** add `req.Close = true` in `installPKG` (transport.go:126-143) so
   plugin installs do not pool idle TLS connections. `defer client.CloseIdleConnections()`
   additionally covers the F11 allocation churn (it is a no-op on the already-`Close:true`
   `getFirmwareVersion` path). No side effects identified.
2. **F2 — four one-liners:** drain non-200 bodies with a **bounded** drain
   (`io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))`) before return in the
   Ollama/OpenAI generate + health paths, so failing backends do not churn the default
   keep-alive pool on every dashboard render. Bound the drain so a large HTML error page
   cannot re-introduce the latency the health timeout exists to bound.
3. **F3 — guard the nil (hardening only; branch is currently unreachable):** in
   `authCheckPassword`, fail loudly with a logged `[AUTH][ERROR]` when `refHash` is nil
   after the fallback decode, instead of silently comparing against nil. While there,
   refresh the stale "e.g. a test helper" comment (the helper arms `refHash` directly) or
   delete the dead fallback. No test regresses.
4. **F5 — policy note:** adopt "no secrets in `displayChan` lines" as a review rule (the
   Mongo-credential shape is already pinned by
   `TestUnifiExportNeverExposesMongoCredentials`); optionally sanitize known secret shapes
   in `appendProgress` — without touching the `[BACKUP]`/`[UNIFI]` tags pinned by
   `TestProgressDashboardStatsContract`. Do **not** gate `/progress` behind admin as a
   casual fix: it changes the monitoring-mode UX and breaks existing unauthenticated
   `/progress` tests.
5. **F4 / F12 — documentation:** record in the README that the global lockout escape is a
   **daemon restart** (state is in-memory; there is no SIGHUP handling — `kill -HUP` kills
   the process by default) or waiting the lockout out (the 6 h idle reset clears the fail
   *counter* only, never an armed `lockUntil`), and the plain-HTTP token risk. Corrected
   numbers: largest single lockout ≈ 121.4 days (`10 << 20` s), cumulative ≈ 242.7 days
   after 21 consecutive failures. Capping the backoff at ~1 h is a deliberate security
   trade-off, not a bug fix.
6. **F6 — delete, do NOT join:** remove the dead `display` WaitGroup (`display.Add(1)` in
   srv.go:37, `display.Done()` in littlehelper.go:109). Adding `display.Wait()` to the
   one-shot shutdown would **deadlock**: `close(displayChan)` exists nowhere, so `Done`
   never fires and `Wait` blocks forever. Also correct the stale AGENTS.md sentence
   claiming one-shot mode "close[s] `displayChan`, wait[s]".
7. **Cosmetics (F7, F8, F10):** drop or log the unused `server` param; replace the
   `WriteString` concatenation with a builder; move the `sleep` default out of the daemon
   branch. All side-effect free.
8. **F9 — no action, false positive:** Go's `os.Rename` on Windows already replaces
   existing targets (`MoveFileEx` + `MOVEFILE_REPLACE_EXISTING`, and Go opens files with
   `FILE_SHARE_DELETE`). F12 (conditional `Secure`) stays an accepted-risk design decision —
   keep it, document it.

---

## Verification Pass Results (2026-12-09, second pass)

Every finding was re-verified item by item against the code at `de6a3fd` before any fix is
implemented. Baseline re-confirmed on the verification machine: `go build ./...`,
`go vet ./...` and `go test -count=1 -timeout 300s ./...` all pass (74.7 s).

| Finding | Verdict | Correction / side-effect note |
|---------|---------|-------------------------------|
| F1 | REAL | `req.Close = true` fix is safe and matches the `getRequest` policy; no regressions |
| F2 | REAL | Use a `LimitReader`-bounded drain; health probes do run per `/config` render (config-dashboard.go:158,193) |
| F3 | REAL (trap), currently unreachable | Even `armTestAuth` arms `refHash` (littlehelper_test.go:8127); in-code comment is stale; proposed fix regresses nothing |
| F4 | REAL (design) | Arithmetic corrected: max single lockout 10,485,760 s ≈ 121.4 d (not 127 d); cumulative after 21 failures ≈ 242.7 d (not ~121 d). No SIGHUP handling exists — `kill -HUP` is not an escape hatch. The 6 h idle reset clears `fails` only, never an armed `lockUntil` |
| F5 | REAL (regression risk) | Mongo-credential leak shape already test-guarded; admin-gating `/progress` would break monitoring UX + existing unauthenticated tests |
| F6 | REAL (cosmetic) | **Proposed `display.Wait()` fix would deadlock** — `close(displayChan)` exists nowhere; only "drop the WaitGroup" is safe. AGENTS.md one-shot description is stale |
| F7 | REAL | gopls `unusedparams` diagnostic confirmed (transport.go:233) |
| F8 | REAL | gopls `writestring` diagnostic confirmed (audit.go:207) |
| F9 | **FALSE POSITIVE** | Go `os.Rename` on Windows = `MoveFileEx(MOVEFILE_REPLACE_EXISTING)`; Go files open with `FILE_SHARE_DELETE`; same-directory temp rules out cross-volume. Not a bug |
| F10 | REAL (invisible) | `sleep="0"` (setup.go:430) is never rendered outside daemon mode (srv.go:43-46); any fix must not add a new `Setup()` fatal path for one-shot mode |
| F11 | PARTIALLY REAL | Leak half applies to `installPKG` only (=F1); `getFirmwareVersion` already sends `Connection: close` via `getRequest`, so only allocation churn. Shared-client refactor is not drop-in (`http.Client.Timeout` is per-client, `opnClient` is per-call) |
| F12 | REAL (design) | Confirmed at auth-http.go:218-220, used at 126/148; documentation-only action |

**Net result:** 10 real findings (of which 1 false positive removed → 11 items triaged:
9 real incl. design notes, 1 partially real/refined, 1 false positive), 0 crash- or
data-corruption-class, and one proposed fix (F6 `display.Wait()`) identified as
deadlock-prone and removed from the recommendations.

---

## Implementation Status (2026-12-09, third pass — fixes applied)

The verified-safe fixes were implemented after the verification pass; each carries a
regression test that fails on the old code and passes on the new:

| Finding | Fix | Test |
|---------|-----|------|
| F1 | `req.Close = true` in `installPKG` (transport.go) — plugin installs never pool an OPNsense API stream | `TestInstallPKGRequestClosesConnection` (TLS httptest server asserts the request carries `Connection: close`) |
| F2 | new `drainResponse` helper (bounded by `_drainLimitBytes`, 4096) called on all four non-200 paths in ollama.go (Ollama/OpenAI generate + health) | `TestOllamaGenerateDrainsNon200Body` (two 500 probes must share one keep-alive conn) + `TestDrainResponseBounded` (drain never reads past the bound) |
| F3 | `authCheckPassword` refuses with a logged `[AUTH][ERROR][FAIL:INVALID-CREDENTIAL-STATE]` when `refHash` is nil after the fallback decode — instead of comparing against nil; stale "test helper" comment refreshed; no lockout/fail-counter bump on this path | `TestAuthCheckPasswordRefusesInvalidCredentialState` (corrupt-hash state yields the explicit error, `fails==0`, lockout unarmed) |
| F6 | dead `display` WaitGroup deleted (`Add` in srv.go, `Done` in littlehelper.go, var declaration); the deadlock-prone `display.Wait()` option was NOT implemented | covered by `go vet`/build |
| F7 | unused `server` parameter dropped from `fetchXMLAttempt` (transport.go) + call site | gopls `unusedparams` diagnostic gone |
| F8 | audit.go `WriteString` concatenation split into separate calls | gopls `writestring` diagnostic gone |
| — | AGENTS.md corrected: one-shot mode described as "return immediately, `displayChan` deliberately never closed" (was: stale "close `displayChan`, wait") and latest-tag pointer bumped | `TestDocsShowCurrentSemVer` / `TestSemVerFormatAndTagSync` |
| — | Release sync: `SemVer` → `v0.1.250` in api.go, docs artwork banners updated (hero + console SVGs, 299 tagged releases) | `TestDocsShowCurrentSemVer` |

Not implemented (deliberate): F4 (design — global lockout backoff cap is a security
trade-off; README doc note still open), F5 (policy — `/progress` stays open in
monitoring mode; review rule + optional `appendProgress` sanitisation still open),
F9 (false positive), F10 (cosmetic, invisible today — left untouched), F11 (allocation
churn only; the leak half is fixed by F1), F12 (design — README plain-HTTP token note
still open). Full suite re-run green after the changes.

*No code was changed during this hunt; build/vet/test/race baseline above is unchanged
by this report.* (Superseded by the implementation pass: see *Implementation Status*.)
---

# Bug Hunt Report — 2026-12-10 (second hunt)

- **Date:** 2026-12-10
- **Commit audited:** `bc9c3bc` ("Fix verified bug-hunt findings: connection hygiene, auth-state guard, dead code")
- **Scope:** whole module, five category lenses (auth/HTTP access control, store/git/ledger,
  concurrency/lifecycle, network transport/integrations, WebUI rendering). Each lens ran as an
  independent read-only hunt; every reported finding was re-verified against the code and its
  callers before a fix was implemented. The concurrency lens agent returned no usable report;
  its scope (main loop, tick channels, log engine, status globals) was re-audited inline.
- **Baseline:** `go build ./...`, `go vet ./...` and `go test -count=1 ./...` all pass at `bc9c3bc`.
- **Policy:** only verified bugs were fixed; each fix carries a regression test that fails on the
  old code and passes on the new (proven by stashing the fix and re-running each test). Findings
  that are design trade-offs, unproven, or disproved are reported below and were **not** changed.

## Verified and fixed (11)

| # | Area | Bug | Fix + test |
|---|------|-----|------------|
| B1 | status.go | A failed hive/Unifi tile **stacked one error meta box per failed pass** (`failTile` never removed the previous box): after N failing passes the index page carried N identical "Error" boxes and stale reasons from earlier passes; unbounded growth for as long as an outage lasts | `failTile` strips the previous `meta-box meta-err` before the caller appends the new one (`status.go`). Test: `TestFailedTileKeepsSingleErrorBox` (fails on old code) |
| B2 | actionOPN.go | The **only terminal line an unchanged server emits was `OPN_DEBUG`-gated**, so the forced-backup dashboard's "servers done" counter and progress bar never advanced for unchanged hosts — contradicting the documented per-member-line contract (AGENTS.md) and `TestProgressDashboardStatsContract` | Line emitted at default verbosity (`actionOPN.go`). Test: `TestActionOPNNoChangeLineNotDebugGated` |
| B3 | httpd-ui.go / setup.go | The progress page's **180 s `<meta http-equiv="refresh">` fired even with JS running**: mid-pass (a forced pass can hold a model-assisted commit for many minutes) and even after the operator pressed `[ Stay ]`, bouncing them to `/` | The dashboard script removes the fallback meta once it takes over navigation (kept as the no-JS fallback). Test: `TestForceDashboardRetiresMetaRefreshFallback` |
| B4 | config-dashboard.go | **Unrecognised `OPN_*` vars were echoed raw** on the unauthenticated `/config` page — a typo'd secret name (`OPN_API_SECRET` for `OPN_APISECRET`) leaked its value to any monitoring client | Unknown vars render name-only as "set (value hidden)". Test: `TestConfigDashboardHidesUnknownEnvValues` |
| B5 | srvHttpd.go | The WebUI server **never timed out a slow request body**: `IdleTimeout` does not apply while a handler reads the body, so a trickling unauthenticated POST held its goroutine, fd (and the shared Argon2 login lane) open indefinitely — the "can never pin the daemon's fds" comment was wrong | `ReadTimeout: 30 s` via the new `newHTTPDServer` factory (`WriteTimeout` stays unset: `/progress` streams). Test: `TestHTTPDReadTimeoutBoundsSlowBody` (a real slow-body client; fails on old code) |
| B6 | auth-http.go | The **logout cookie-clearing response lacked `SameSite=Strict`** (login carries it), so browsers applied the deletion under different rules than the stored cookie | Attribute added. Test: `TestLogoutCookieCarriesSameSite` |
| B7 | auth-http.go | After a login lock expired with the page open, the nav bar kept showing **"ADMIN LOCKED"** and the `[ Locked Ns ]` button stayed disabled — stale and misleading (the session is monitoring mode) | Poller restores `MONITORING`, and reloads the page when the lock clears so the server re-renders `[ Authenticate ]` (skipped while the auth dialog is open, to keep a typed password). Test: `TestAuthJSLockExpiryRestoresMonitoring` |
| B8 | transport.go | `installPKG` **concatenated the plugin name into the URL path unescaped**; a stray `?`/`#`/`/` from the master's plugin list would install a different package or hit another route, still reported as success | `url.PathEscape(pkg)`. Test: `TestInstallPKGEscapesPackageName` |
| B9 | setup.go | `OPN_HTTPD_SERVER` / `OPN_RSYSLOG_SERVER` validation only counted colons, so **`:port`-less values (e.g. `0.0.0.0:`) bound a random port** no target or browser could reach; the syslog collector then failed its client-config check on every pass | New `validHostPort` (host optional, numeric port required) used for both vars. Tests: `TestValidHostPort`, `TestSetupRejectsPortlessListenAddress` |
| B10 | littlehelper.go / srv.go | In one-shot mode (`OPN_NODAEMON`) the main loop **queued its final lines and returned with no handshake** to the display engine; the process exit could drop the tail of the output (commit hash, `[CHANGES-DETECTED]...`) | `flushDisplay()`: an empty sentinel message makes the engine (which handles messages in order) close a wait channel; bounded by a 2 s timeout so a missing/wedged engine can never hang the exit. Tests: `TestFlushDisplayWaitsForQueuedLines`, `TestFlushDisplayGivesUpWithoutEngine` |
| B11 | dashboard.go | `gatherBackupFolder` **counted in-flight `writeAtomic` temp files** (`.store-tmp-*`, staged inside `.archive/`) as archives, so the dashboard could show one extra archive and inflated byte count during a check-in | Temp names excluded from the tally. Test: extended `TestDashboardGatherBackupFolderAndGitRepo` |

### Note on B10's first implementation

The initial `flushDisplay` waited on the *global* `displayFlushWait` inside its `select`, but the
engine nils that global when it closes the channel — a classic nil-channel race that made every
flush time out. The regression test caught it (marker consumed, channel never fired); the wait now
holds the local channel captured under the mutex.

## Reported only (design trade-offs, unproven, or low value — no code change)

- **Session TTL vs cookie Max-Age (auth):** the server slides the 12 h session, but browsers honour
  the cookie's absolute `Max-Age=43200` from login, so an active admin is logged out exactly 12 h
  after login; the server-side map entry then lingers until logout/restart. Fix (drop `MaxAge`,
  lazy-prune expired sessions) changes browser-restart semantics; left as a documented trade-off.
- **Download buttons keyed to a process-global `adminEnabled` (status.go):** rendered unlocked for an
  unauthenticated viewer while *any* session is admin. Not a bypass — `requireAdminFiles` re-checks
  per request — but the button/UI state can mislead. Fixing requires threading per-request admin
  state through ~18 render call sites; left as reported.
- **First progress poll replays history (httpd-ui.go):** `since=0` plus the 512-line ring means the
  first poll after `/force` counts error lines from a *previous* pass until `busy` flips. Reported;
  a `since` seeded from the ring's current seq at page render would fix it.
- **No fsync on backup store writes (store.go):** a power loss between the `sha256.db` append and
  the archive rename could orphan a payload the hash log claims exists. Reported; fix costs write
  latency per check-in and was not taken.
- **Ledger-verify failure still pushes one tick later (git.go):** `gitCheckIn` skips `gitPush` only
  for the tick that found the leaked commit; the next tick pushes unconditionally (upstream
  configured), publishing the tainted commit. Requires a "tainted HEAD" latch or branch reset —
  a behaviour change to the reconcile logic; reported, not changed.
- **Worktree status cost per commit (git.go):** staging N files runs the full `wtree.Status()` N+1
  times (go-git `Add` without `SkipStatus`); quadratic in changed files. `AddWithOptions{SkipStatus:
  true}` is drop-in for adds but the delete path relies on the internal status; reported only.
- **Dashboard render cost (dashboard.go):** every unauthenticated `GET /` walks the whole store,
  opens the repo twice, runs `wtree.Status()` and walks up to 50k commits twice when local/upstream
  diverge — a cheap CPU/IO amplifier for a refresh loop. By design (freshness over caching);
  reported.
- **CSRF logout edge:** `SameSite=Strict` now also on the clearing cookie (B6) largely closes it.
- **Unvalidated full-file diffs to the model endpoint (ollama.go):** files ≤16 KiB are sent whole,
  secrets included, to `OPENAPI_DESC_URL` / Ollama. Documented as a privacy consideration.
- **Aged rsyslog config fields:** `checkRSysLogConfig` compares only host/port; level/facility/
  program/certificate/UUID drift is not reconciled. Appears deliberate.

## Disproved during verification (not a bug)

- **"Nested store opens the parent git repo"** (store/git lens): go-git v5.19.4's `PlainOpen`
  defaults `DetectDotGit` to **false** — it does *not* walk parent directories — so a store inside
  another worktree always gets its own repository. A reproduction (`TestZZNestProbe`) confirmed
  `.git` is created inside the store and the parent repo is untouched. The speculative
  `PlainOpenWithOptions` change and its test were **reverted**.
- One leftover artifact of the previous hunt (`zz_throwaway_verify_test.go`, untracked) reproduced
  B1 before the fix and was removed once the real regression test (`TestFailedTileKeepsSingleErrorBox`)
  landed.

## Side-effect checks

- `go build ./...`, `go vet ./...`, `gofmt -l .` clean; full `go test -count=1 ./...` green (~80 s
  with the new tests) before commit.
- All existing contract tests still pass: `TestProgressDashboardStatsContract`, ledger
  never-committed suite, `TestAuthJSDefinesLoginHelpers`, `TestHiveIndexRefreshIsIdleAware`,
  `TestWebUILowResourceBudget`, `TestCheckIntoStoreRotation`, `TestCheckIntoStoreArchiveNameCollision`,
  `TestRawEnvRecognisesEverySupportedVar`, `TestSourceRepoTracksNoLedger` (the store-repo boundary
  change was reverted before release).
- No behaviour change intended beyond the fixes: `/force` stays open, `/progress` stays open in
  monitoring mode, `OPN_*` presence-based booleans untouched, httpd/rsyslog default listeners
  unchanged (`127.0.0.1:6464` etc. all carry a port).
