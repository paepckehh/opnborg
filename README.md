<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/hero-light.svg">
    <img src="docs/hero-dark.svg" width="100%" alt="OPNBORG: self-hosted OPNsense fleet control plane, one static binary that backs up, syncs and audits every firewall">
  </picture>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/CGO-free-10B981?style=for-the-badge&logo=go&logoColor=white" alt="CGO-free">
  <img src="https://img.shields.io/badge/one-static-binary-4A9EFF?style=for-the-badge&logo=linux&logoColor=white" alt="one static binary">
  <img src="https://img.shields.io/badge/go--git-embedded-F05032?style=for-the-badge&logo=git&logoColor=white" alt="go-git embedded">
  <img src="https://img.shields.io/badge/SQLite-ledger-06B6D4?style=for-the-badge&logo=sqlite&logoColor=white" alt="SQLite approval ledger">
  <img src="https://img.shields.io/badge/Argon2id-WebUI--auth-7C3AED?style=for-the-badge&logo=letsencrypt&logoColor=white" alt="Argon2id WebUI auth">
  <img src="https://img.shields.io/badge/AI-Ollama%20%C2%B7%20OpenAI-FF3670?style=for-the-badge&logo=ollama&logoColor=white" alt="Ollama or OpenAI-compatible model">
  <img src="https://img.shields.io/badge/deps-10_direct-F59E0B?style=for-the-badge&logo=go&logoColor=white" alt="10 direct dependencies">
  <a href="https://pkg.go.dev/paepcke.de/opnborg"><img src="https://pkg.go.dev/badge/paepcke.de/opnborg.svg" alt="Go Reference"></a>
  <a href="https://goreportcard.com/report/paepcke.de/opnborg"><img src="https://goreportcard.com/badge/paepcke.de/opnborg" alt="Go Report Card"></a>
  <a href="https://github.com/paepckehh/opnborg/releases/latest"><img src="https://img.shields.io/github/v/release/paepckehh/opnborg?style=for-the-badge" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-BSD%203--Clause-0EA5E9?style=for-the-badge" alt="BSD 3-Clause"></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/established-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/established-light.svg">
    <img src="docs/established-light.svg" width="100%" alt="OPNBORG: established in September 2024, 2 years of continuous public development on GitHub, 311+ tagged releases">
  </picture>
</p>

<h1 align="center">OPNBORG</h1>
<p align="center"><strong>Resistance is futile. Your OPNsense will be assimilated.</strong><br>
One binary for your entire firewall fleet: backed up, SHA-256 deduplicated,
synced, reviewed by a local model, committed to git and audited from a single page.</p>

<p align="center">
  <a href="#-why-you-want-this"><kbd>Why</kbd></a> ·
  <a href="#-how-a-pass-flows"><kbd>How it works</kbd></a> ·
  <a href="#-quickstart"><kbd>Quickstart</kbd></a> ·
  <a href="#-screenshots"><kbd>Screenshots</kbd></a> ·
  <a href="#-configuration"><kbd>Configuration</kbd></a> ·
  <a href="#-security-model"><kbd>Security</kbd></a> ·
  <a href="#-faq"><kbd>FAQ</kbd></a> ·
  <a href="AGENTS.md"><kbd>AGENTS.md</kbd></a>
</p>

---

> [!WARNING]
> **OPNsense 26.7.7 with lighttpd + kernel TLS (kTLS) can send truncated backup XML** (more body bytes than its declared `Content-Length`), so a backup download fails or yields a partial config. Disable kTLS on the appliance (`kern.ipc.tls.enable=0` in `/boot/loader.conf`, then reboot) or set `OPN_TLS_MAX_VERSION=1.2`. Root cause and permanent fix (Caddy): [OPNsense backup framing RCA](docs/rca-2026-10-27-opnsense-backup-download-framing.md).

> [!TIP]
> **TL;DR** — point it at one firewall, open `http://localhost:6464`, and you get a hive dashboard,
> a deduplicated archive, and a git repo whose commit messages were written by your own model.
> No agents on the firewalls. No database server. No runtime dependencies.
>
> ```sh
> OPN_TARGETS='opn01.lan:8443' OPN_APIKEY='...' OPN_APISECRET='...' \
>   go run paepcke.de/opnborg/cmd/opnborg@main
> # ▸ WebUI live at http://localhost:6464
> ```

## 🚀 Why you want this

- **Your fleet, one binary.** Backups, plugin and syslog sync, Unifi handling, an audit UI and a
  git store in a single `CGO_ENABLED=0` artifact. Nothing to install on the appliance.
- **No change is ever lost.** Every pass is SHA-256 hashed against the previous config. Unchanged
  configs are skipped, changed ones land in a timestamped archive with pointer rotation.
- **Your model writes the changelog.** A local Ollama model, or any OpenAI-compatible endpoint,
  reads an enriched diff and returns a headline, a security summary and a severity tag as the
  commit message.
- **Nothing secret leaves the ledger.** The SQLite approval ledger lives in `.db/` and is kept out
  of git by four independent layers, including a hardwired staging guard and a post-commit check.
- **Monitoring is open, changes are locked.** The WebUI is read-only without a session; admin
  actions unlock per browser session behind Argon2id credentials.
- **Zero trust in the network.** The OPNsense API is used with an explicit SPKI key pin, never the
  OS trust store.

## 🧭 How a pass flows

```mermaid
flowchart LR
    subgraph fleet["🏰 Your fleet"]
        OPN["OPNsense<br/>firewalls"]
        UNI["Unifi<br/>controller"]
    end

    subgraph borg["⚙️ opnborg — one static binary"]
        PULL["Pull<br/>HTTPS + SPKI pin"]
        DEDUP{"SHA-256<br/>changed?"}
        STORE["Archive<br/>timestamp + rotate"]
        GIT["go-git<br/>stage · commit"]
        AI["Local model<br/>review + tag"]
        LEDGER[("Approval ledger<br/>SQLite · gitignored")]
        UI["WebUI :6464<br/>hive · audit · config"]
        SYS["RFC5424<br/>syslog sink"]
    end

    OPN -->|"config XML"| PULL
    UNI -->|".unf"| PULL
    PULL --> DEDUP
    DEDUP --"no change"--> UI
    DEDUP --"new config"--> STORE
    STORE --> GIT
    GIT --> AI
    AI -->|"headline + severity"| GIT
    GIT --> LEDGER
    GIT -->|"SSH push"| UP[("upstream<br/>git remote")]
    GIT --> UI
    OPN -->|"logs"| SYS
    SYS --> UI
    style DEDUP stroke:#d29922,stroke-width:2px
    style AI stroke:#ff5ec4,stroke-width:2px
    style LEDGER stroke:#3fb950,stroke-width:2px
```

1. **Pull** — the daemon polls each target over HTTPS (OS trust store intentionally bypassed,
   `OPN_TLSKEYPIN` used for MitM-proofing) and fetches the live config.
2. **Diff & dedup** — a SHA-256 of the payload is compared with the previous `CONFIG-CURRENT`.
   No change, no write. Change, and the XML is archived and the symlinks rotate.
3. **Commit** — the storage directory is a git repo. Each pass stages the changed files, skips
   the approval ledger through hardwired path guards, and commits.
4. **Review** — if a model is configured, an enriched diff (file metadata, widened hunks,
   detected XML sections) is sent to Ollama or an OpenAI-compatible endpoint. The model's answer
   *is* the commit message, including a `tag:` severity line.
5. **Surface** — the WebUI renders the hive, the audit history, and the approval ledger.

### 🧟 A change, end to end

```mermaid
sequenceDiagram
    autonumber
    participant F as OPNsense
    participant D as opnborg
    participant M as Local model
    participant G as git store
    participant O as Operator

    F->>D: live config XML
    D->>D: SHA-256 vs CONFIG-CURRENT
    Note right of D: unchanged → nothing is written
    D->>G: archive + stage changed files
    D->>M: enriched diff
    M-->>D: headline + security summary + `tag:`
    D->>G: commit, ledger paths hard-blocked
    G-->>O: BorgAUDIT page with diff and threat map
    O->>G: approve or flag `needs-review`
```

## ✨ Features

| | Feature | What it actually does |
| --- | --- | --- |
| 🖥️ | **Hive dashboard** | Live version, reachability and backup state per firewall, rendered as static SVG by an embedded HTTP server. No JS framework, no build step. |
| 💾 | **Smart backups** | Every pass is SHA-256 hashed; unchanged configs are skipped, changed ones land in a timestamped `.archive/` with `CONFIG-CURRENT` / `CONFIG-LAST` rotation. |
| 🔁 | **Fleet sync** | Pick a master host; its plugin set and remote-syslog client config are replicated to every other target, so the hive never drifts. |
| 🤖 | **AI security audit** | A local LLM (Ollama, or any OpenAI-compatible endpoint) reads an enriched diff and writes the commit message: headline, security summary, and a `tag: low\|medium\|high\|critical` line. |
| 🧟 | **BorgAUDIT** | Commit-history review page: full diffs, a threat-level map, the admin who performed each change, and a per-commit approval ledger. |
| 🎛️ | **Unifi aware** | `.unf` backups, autoBackup folder watch, and inventory export (CSV/JSON) from the same binary, on the same dashboard. |
| 📜 | **Syslog collector** | Built-in RFC5424 server with rotated retention. Point your firewalls at it and read them from the WebUI host. |
| 🔐 | **Two-mode WebUI** | Monitoring is always read-only and open; sensitive actions unlock per browser session behind Argon2id credentials. |
| ☁️ | **Git native** | go-git manages the storage repo: commit per backup pass, aggressive repack, SSH upstream push with host-key pinning. No git binary required. |
| 📦 | **One static binary** | `CGO_ENABLED=0`, embedded assets, zero runtime deps. Linux, BSD, macOS, Windows on amd64/arm64/armv7. |

## 📸 Screenshots

> Real captures from a live `opnborg` daemon, not mockups: a four-member edge hive is backed up,
> reviewed by the model, committed to git, and displayed in the dark WebUI theme, authenticated
> as an admin so the full diff and approval controls are visible.

<details open>
<summary><b>🖥️ The hive, fleet status at a glance</b></summary>
<br>

<img src="docs/screenshot-hive.jpg" width="100%" alt="OPNBORG hive dashboard showing four OPNsense members in admin mode, live firmware versions, asset tags, last-seen times, archive links and the BorgDASHBOARD store and git summary">

Every member tile carries its live firmware version, asset tag, last-seen time and
`current.xml` / `.archive` links, here with one member degraded so the status colors are visible.
The BorgDASHBOARD below summarises the backup store, the local git repo and upstream sync health.
</details>

<details open>
<summary><b>🧟 BorgAUDIT, the AI-reviewed change history</b></summary>
<br>

<img src="docs/screenshot-audit.jpg" width="100%" alt="BorgAUDIT page with the security threat level summary, five severity-tagged commits, expanded unified diffs and approved and pending approval states">

Threat-level summary, severity-tagged commits, and a full unified diff on demand.
Two changes are approved in the ledger; a `critical, needs-review` DMZ rule change is still
waiting for the operator, and the severity map at the top filters the list on click.
</details>

<details open>
<summary><b>⚡ Live backup console, force a pass and watch it stream</b></summary>
<br>

<img src="docs/screenshot-progress.jpg" width="100%" alt="OPNBORG forced backup progress view with the radar animation, progress bar, four live server and seven change counters and a streaming per-server log">

`/force` arms a pass; this page streams the daemon log line by line, shows live
stats (16 lines · 4 servers · 7 changes · 0 errors in this capture), and redirects back to the
hive when the pass completes.
</details>

<details>
<summary><b>🔧 Config dashboard, every parsed env knob and live probes</b></summary>
<br>

<img src="docs/screenshot-config.jpg" width="100%" alt="OPNBORG config dashboard tiles for backup targets, auth mode, git storage, OpenAI model probe, WebUI and monitoring links">

Startup configuration, masked secrets, Argon2id auth state, the git store, and live model
probes (server reachable, REST API ready, model found), all on one page.
</details>

<details open>
<summary><b>🖨️ Real console output, version, commit and colored status lines</b></summary>
<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshot-console-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/screenshot-console-light.svg">
  <img src="docs/screenshot-console-dark.svg" width="100%" alt="OPNBORG terminal output showing the startup version and commit, git repo init, auth, per-server backup lines in green, a yellow retry warning and a red fetch error">
</picture>

Exactly what a pass looks like on a real tty: `[OK]`/`[SUCCESS]`/`[FINISH]` green,
`[WARN]` yellow, `[ERROR]`/`[FAIL]` red, `[START*]` cyan. Color is emitted only for
interactive stdout, set `NO_COLOR` or `OPN_NOCOLOR` to pipe plain text.
`./opnborg -v` prints the same SemVer + build commit shown at startup.
</details>

## ⚡ Quickstart

### Run from source

```sh
OPN_PATH='/tmp/opn' \
OPN_TARGETS='opn01.lan:8443,opn02.lan:8443' \
OPN_APIKEY='...' \
OPN_APISECRET='...' \
go run paepcke.de/opnborg/cmd/opnborg@main
```

Prebuilt binaries: **[Releases](https://github.com/paepckehh/opnborg/releases)** ·
`go install paepcke.de/opnborg/cmd/opnborg@main`

Add `OPN_NODAEMON=1` for a single pass instead of the daemon.

`./opnborg -v` prints the release SemVer plus the embedded build commit, and every startup logs
the same `[VERSION:…][COMMIT:…]` pair, so you always know exactly which artifact is deployed.

<details>
<summary><b>🐳 Docker / Docker Compose</b>, distroless, <code>linux/amd64</code> + <code>linux/arm64</code></summary>

Published from every `v*` tag to [ghcr.io/paepckehh/opnborg](https://github.com/paepckehh/opnborg/pkgs/container/opnborg). Tags: `latest`, `edge`, `v0`, `v0.1`, exact release.

```yaml
services:
  opnborg:
    image: ghcr.io/paepckehh/opnborg:latest
    restart: unless-stopped
    ports: ["6464:6464"]
    volumes: [opnborg-data:/var/opnborg]
    environment:
      OPN_TARGETS: "opn01.lan:443,opn02.lan:443"
      OPN_APIKEY: "+RIb6YWNdcDWMMM7W5ZY..."
      OPN_APISECRET: "8VbjM3HKKqQW2ozO..."

volumes:
  opnborg-data:
```

> [!WARNING]
> Expose `6464` to trusted networks only, and arm `OPN_AUTH_HASH` / `OPN_AUTH_SALT` to unlock admin mode.

</details>

<details>
<summary><b>❄️ NixOS / Nix</b></summary>

Available as a [Nix package](https://search.nixos.org/packages?channel=unstable&from=0&size=50&sort=relevance&type=packages&query=opnborg). Ready-made modules in this repo:

`opnborg-docker.nix` · `opnborg-docker-complex.nix` · `opnborg-prometheus-grafana.nix` (Prometheus + Grafana; Wazuh/Influx/Graylog WIP)

</details>

## 🔧 Configuration

Everything is **environment variables**. The binary accepts only `-v` / `-h`. A local `.env`
file is auto-loaded. Ready-to-use examples live in the repo: `example.sh`,
`example-env-config-simple.sh`, `example-env-config-complex.sh`, `example-env-config-unifi.sh`,
`example-env-config-dev.sh`.

> [!IMPORTANT]
> **Booleans are presence-based.** `OPN_DEBUG=0` and `OPN_DEBUG=false` are both **true**.
> Unset the variable to disable a feature. `OPN_GIT_ENABLE` is opt-in.

<details open>
<summary><b>🎯 Basics</b></summary>

| Variable | Default | Description |
| --- | --- | --- |
| `OPN_APIKEY` / `OPN_APISECRET` | — | OPNsense backup user API credentials *(required)* |
| `OPN_TARGETS` | — | Comma-separated targets, optional `#<asset-tag>` (`opn01.lan:8443#RACK-PROD01`) |
| `OPN_TARGETS_<GROUP>` | — | Named groups: `OPN_TARGETS_INTRANET='opn01.lan:8443,...'` |
| `OPN_TARGETS_DESC_<GROUP>` | — | WebUI group description |
| `OPN_TARGETS_IMGURL_<GROUP>` | — | WebUI group image URL (description becomes the tooltip) |
| `OPN_PATH` | `.` | Backup store path |
| `OPN_TLSKEYPIN` | — | SPKI SHA-256 keypin, MitM-proofing for the OPNsense API |
| `OPN_TLS_MIN_VERSION` | `1.3` | Minimum TLS version for OPNsense API fetches (`1.2` / `1.3`) |
| `OPN_TLS_MAX_VERSION` | `1.3` | Maximum TLS version. Set to `1.2` when an appliance's FreeBSD kTLS record stream corrupts TLS 1.3 backup downloads |
| `OPN_SLEEP` | `3600` | Poll interval in seconds (min `10`) |
| `OPN_MASTER` | — | Master host, replicate its config across the hive |
| `OPN_SYNC_PKG` | — | Sync installed plugins from master to all targets |
| `OPN_EMAIL` | `git@opnborg` | Git commit author email |
| `OPN_NODAEMON` | — | One-shot mode: single pass, then exit |
| `OPN_DEBUG` | — | Verbose debug logging |
| `OPN_NOCOLOR` | — | Disable ANSI colors on stdout (also honors `NO_COLOR`) |

</details>

<details>
<summary><b>☁️ Git store</b>, native go-git, no external binary</summary>

`OPN_PATH` is managed as a git repo: auto-init, `.gitignore` upkeep, commit per backup pass,
aggressive repack (delta window = 250) after each commit.

| Variable | Description |
| --- | --- |
| `OPN_GIT_ENABLE` | Auto commit each backup pass, opt-in |
| `OPN_GIT_UPSTREAM` | SSH remote to push to; unset = local-only |
| `OPN_GIT_SSH_KEY` | PEM private key for upstream auth (required with upstream) |
| `OPN_GIT_SSH_HOSTKEY` | `SHA256:<base64>` host-key pin; unset skips verification |

</details>

<details>
<summary><b>🤖 AI security audit</b>, Ollama first, OpenAI-compatible fallback</summary>

The LLM reads an enriched diff and writes the commit message: a headline, a short security
summary, and a trailing `tag: low|medium|high|critical[, needs-review]` line that is surfaced on
the BorgAUDIT page. Requires `OPN_GIT_ENABLE`.

```sh
export OLLAMA_DESC_URL='http://localhost:11434'
export OLLAMA_DESC_MODEL='llama3'

# optional fallback (used when Ollama is unset or fails):
export OPENAPI_DESC_URL='http://192.168.6.222:11434/v1'   # model defaults to gpt-4o-mini
# export OPENAPI_DESC_MODEL='...'
# export OPENAPI_DESC_TOKEN='...'
```

`.unf`-only commits and any model failure fall back to `opnborg auto update`, the backup
pipeline never blocks on a model.

</details>

<details>
<summary><b>🔐 WebUI auth</b>, monitoring by default, admin opt-in</summary>

Monitoring mode is always open (green badge): dashboards, audit page, progress. Sensitive
actions (config downloads, audit diffs, forced backup, approvals) require an admin session
(red/yellow badge): Argon2id (time=8, 64 MiB) credentials, HttpOnly SameSite=Strict cookies,
12 h sliding TTL, exponential global lockout on failed logins.

Generate `OPN_AUTH_HASH` + `OPN_AUTH_SALT` from a password on the `/auth-hash` page. The
password is never stored or logged. Without valid credentials, login is impossible and sensitive
paths return **403 Forbidden**.

</details>

<details>
<summary><b>🖥️ WebUI routes & HTTP options</b></summary>

| Route | Access | What |
| --- | --- | --- |
| `/` | open | Hive dashboard |
| `/config` | open | Auth, AI, git & store tiles |
| `/audit` | open | BorgAUDIT, commit history, threat dashboard |
| `/progress` | open | Live forced-backup progress |
| `/force` | open | Trigger a backup pass now |
| `/files/` | admin | Config downloads |
| `/approve`, `/approve-all` | admin | Approval ledger actions (POST) |
| `/auth/*`, `/auth-hash` | open | Login/logout/state, credential generator |

| Variable | Default | Description |
| --- | --- | --- |
| `OPN_HTTPD_SERVER` | `127.0.0.1:6464` | Listen address |
| `OPN_HTTPD_DISABLE` | — | Turn the WebUI off |
| `OPN_HTTPD_CACERT` / `OPN_HTTPD_CAKEY` | — | Enable HTTPS |
| `OPN_HTTPD_CACLIENT` | — | Enforce mTLS |
| `OPN_HTTPD_COLOR_FG` / `OPN_HTTPD_COLOR_BG` | `white` / `#333333` | Theme colors |
| `OPN_RSYSLOG_ENABLE` + `OPN_RSYSLOG_SERVER` | — | Built-in RFC5424 collector (e.g. `192.168.0.1:5140`) |

</details>

<details>
<summary><b>🎛️ Unifi controller</b>, backups, watch, inventory</summary>

```sh
export OPN_UNIFI_WEBUI='https://192.168.1.10:8443#RACK-PROD03'
export OPN_UNIFI_BACKUP_USER='backup'
export OPN_UNIFI_BACKUP_SECRET='start'
export OPN_UNIFI_VERSION='8.5.6'              # required
# optional:
export OPN_UNIFI_WATCH_PATH='/var/lib/unifi/data/backup/autobackup'  # watch-only deploy is valid
export OPN_UNIFI_EXPORT='1'; export OPN_UNIFI_FORMAT='csv'           # or 'json'
export OPN_UNIFI_MONGODB_URI='mongodb://127.0.0.1:27117'
export OPN_UNIFI_BACKUP_DESC='Network controller'   # (+_IMGURL) like target groups
```

</details>

<details>
<summary><b>📈 Observability links</b>, Prometheus, Grafana, Wazuh</summary>

`OPN_PROMETHEUS_WEBUI` · `OPN_WAZUH_WEBUI` · `OPN_GRAFANA_WEBUI` · `OPN_GRAFANA_DASHBOARD_FREEBSD` · `OPN_GRAFANA_DASHBOARD_HAPROXY` · `OPN_GRAFANA_DASHBOARD_UNIFI`, deep links into your existing monitoring stack, rendered on the dashboard.

</details>

<details>
<summary><b>🗄️ Storage layout</b></summary>

```
<OPN_PATH>/<server>/
  current.xml          # latest backup (admin-only download)
  .archive/<Y>/<M>/<timestamp>-<server>.xml
  CONFIG-CURRENT/LAST  # symlink rotation
  sha256.db            # dedup log
.db/
  approval.db          # security-approval ledger (SQLite, always gitignored)
  approval.db-wal
  approval.db-shm
.git/                  # when OPN_GIT_ENABLE is set
Logs/current.log       # rotated by lumberjack (256 MB, 256 backups, 180 d, gzipped)
```

</details>

## 🧰 Under the hood

| Path | What lives there |
| --- | --- |
| `cmd/opnborg/` | entry point: `-v`/`-h` → `Setup()` → `srv()` loop |
| `api.go`, `setup.go` | the `OPNCall` config struct, ENV parsing and validation |
| `srv.go`, `actionOPN.go` | fleet loop, per-server backup, hive target parsing |
| `transport.go` | HTTPS client: SPKI pin, TLS version range, retry on a fresh connection |
| `store.go` | SHA-256 dedup, archive rotation, `CONFIG-CURRENT/LAST` symlinks |
| `git.go`, `approval.go` | go-git commits + aggressive repack, ledger guards, SQLite approval DB |
| `httpd-*.go`, `auth*.go` | embedded WebUI, two-mode access, Argon2id sessions |
| `audit.go` | commit history, threat map, budgeted unified diffs |
| `ollama.go` | model prompt, retry, Ollama → OpenAI-compatible fallback |
| `srvUnifi*.go` | `.unf` backup, autoBackup folder watch, inventory export |
| `rsyslog-srv.go` | RFC5424 collector with rotated retention |

### 🧪 Test like you mean it

```sh
make check   # gofmt -l . · go vet ./... · go mod tidy -diff
make test    # go test -race -count=1 ./...
```

The suite covers env parsing, the display color classifier, SemVer/tag sync, the fetch retry
policy, TLS version knobs, the auth middleware and lockout, the approval ledger and its four
never-commit guards, git init/commit/push round-trips, Unifi watch and export, audit rendering,
secret masking on the config dashboard, and the WebUI low-resource budget.

## 🔐 Security Model

opnborg is built for people who treat firewall configs as production state:

- **Least-privilege API user**: a dedicated OPNsense user with *Diagnostics: Configuration
  History* (plus *System: Firmware* only if you enable plugin sync).
- **Keypin instead of CA trust**: the OPNsense API is used with an explicit SPKI SHA-256 pin;
  the OS trust store is deliberately not consulted.
- **Two-mode access**: unauthenticated sessions are monitoring-only, always. `current.xml`,
  `current.unf` and the archive are never served without a live admin session, and return 403
  when no credentials are configured at all. A regression test guards this invariant.
- **Constant-time auth**: Argon2id-derived keys compared with `subtle.ConstantTimeCompare`,
  per-session random tokens, global exponential lockout on failed logins.
- **Ledger isolation**: the SQLite approval ledger lives in `.db/` and stays out of your git
  history through four independent layers: the store `.gitignore` (`.db/` plus the three file
  names, reconciled on every startup and every commit), a hardwired staging skip over every
  `approval.db*` path, an index filter (`gitLedgerScrubIndex`) that unstages any ledger path
  before the commit tree is built, even one staged by a manual `git add .`, and a post-commit
  tree verification that fails the tick loudly if ledger content leaked in anyway. A startup
  audit flags ledger paths found in existing history so the blob can be purged upstream. The
  opnborg source checkout carries the same `.gitignore` guard for itself.

## ❓ FAQ

<details>
<summary><b>How do I create an OPNsense API key?</b></summary>

System → Access → Users → add a `backup` user (scrambled password) → grant
*Diagnostics: Configuration History* (+ *System: Firmware* for plugin sync) → API Keys → Add.

</details>

<details>
<summary><b>How do I generate <code>OPN_TLSKEYPIN</code>?</b></summary>

```sh
go run paepcke.de/tlsinfo/cmd/tlsinfo@latest <your-opn-server-name>
# X509 Cert KeyPin [base64] : [FezOCC3qZFzBmD5xRKtDoLgK445Kr0DeJBj2TWVvR9M=]
export OPN_TLSKEYPIN='FezOCC3qZFzBmD5xRKtDoLgK445Kr0DeJBj2TWVvR9M='
```

</details>

<details>
<summary><b>How do I enable the AI audit?</b></summary>

Install [Ollama](https://ollama.com), `ollama pull llama3`, set `OLLAMA_DESC_URL` +
`OLLAMA_DESC_MODEL`, enable `OPN_GIT_ENABLE`, restart. The config dashboard then shows a live
model probe (server reachable, API ready, model ready).

</details>

<details>
<summary><b>How do I arm admin mode?</b></summary>

`/config` → *Create Authentication Env Vars* → copy both `OPN_AUTH_*` lines into your env →
restart. The generator is always available, even when credentials are already armed.

</details>

<details>
<summary><b>Operational notes</b></summary>

- Targets need an explicit port unless `:443`; plain HTTP is unsupported.
- OS trust-store verification is intentionally **off**, use `OPN_TLSKEYPIN`.
- Backup XML downloads are **Connection: close** and retried on a fresh TLS stream (3 attempts): a
  truncated / surplus-framed body (the `Unsolicited response received on idle HTTP channel` +
  `[FAIL:XML-VALIDATION]` pair some OPNsense/FreeBSD kTLS appliances emit) is a per-connection
  record-stream fault, a new connection fixes it. Lower `OPN_TLS_MAX_VERSION` to `1.2` for an
  appliance that trips it on every pass.
- Auth sessions live in process memory only: a restart revokes every admin session.
- The `.db/` ledger directory (database plus WAL sidecars, and anything else inside) is always
  gitignored and hardwire-excluded from commit staging.

</details>

---

<div align="center">

## 🤝 Contributing

PRs welcome. See [`AGENTS.md`](AGENTS.md) for the build, test and release workflow.
BSD 3-Clause, see [LICENSE](LICENSE).

**💖 Sponsors:** [pvz.digital](https://pvz.digital) · [debitor.de](https://debitor.de)
**🧑‍🎨 UX Borg design:** [@Codebase-Torben](https://github.com/Codebase-Torben) & [@Jones71190](https://github.com/Jones71190)

<details>
<summary>📄 Citation</summary>

```bibtex
@misc{opnborg,
  author = {Michael Paepcke},
  title = {Selfhost-able OPNSense Appliance Configuration Management & Backup Portal},
  year = {2024},
  publisher = {GitHub},
  journal = {GitHub repository},
  howpublished = {\url{https://paepcke.de/opnborg}}
}
```

</details>

Made with ⚙️ by [Michael Paepcke](https://paepcke.de), *the hive thanks you for your compliance.*

</div>
