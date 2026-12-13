package opnborg

import (
	"errors"
	"html"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// audit.go serves the "BorgConfigAUDIT" WebUI tile and the per-range audit pages that
// render the storage repo git commit history (commit metadata + full unified
// diff per commit) for the last 24 hours / 7 days / 1 / 3 / 6 months. The audit tile on
// the index page exposes range buttons, each linking to a dedicated page so an
// operator can review recent backup-change history at a glance, with syntax
// highlighting for the diff details.

const (
	// _auditCap bounds the number of commits a single audit page walks and
	// renders so a huge history within the window never stalls the page.
	_auditCap = 250
	// _auditPageDiffBudget bounds the total raw diff bytes embedded in one
	// audit page. Diffs are rendered inline (collapsed, but still parsed into
	// the DOM), so without a page budget a 250-commit window could hand a
	// low-RAM client hundreds of megabytes of markup. Commits past the budget
	// render a short "open in git" note instead of the diff body.
	_auditPageDiffBudget = 4 << 20
	// _auditDiffCap bounds the raw diff payload per single commit so a
	// full-config XML rotation does not blow up the page payload. The rendered
	// size is bounded separately by _auditPageDiffBudget. The diff is
	// truncated with a visible marker when it overflows.
	_auditDiffCap = 512 * 1024
)

// _auditRanges maps the URL range slug to the time window it represents. The
// slug is the single query parameter the audit handler accepts (?range=24h).
var _auditRanges = map[string]time.Duration{
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"1m":  30 * 24 * time.Hour,
	"3m":  90 * 24 * time.Hour,
	"6m":  180 * 24 * time.Hour,
}

// _auditRangeLabels is the human-readable label shown in the page heading and
// the tile button text for each range slug. It is also the fallback order in
// which the tile buttons are emitted.
var _auditRangeLabels = []struct {
	slug  string
	label string
}{
	{"24h", "24 Hours"},
	{"7d", "7 Days"},
	{"1m", "1 Month"},
	{"3m", "3 Months"},
	{"6m", "6 Months"},
}

// _auditDefaultRange is the range served when the request carries no (or an
// unknown) ?range= parameter.
const _auditDefaultRange = "24h"

// getAuditTile renders the "BorgAUDIT" tile for the index page: a short
// heading and the range buttons, each linking to the dedicated audit
// page for that window. The tile is only emitted when git storage management
// is enabled (OPN_GIT_ENABLE): without a git repo there is no commit history
// to audit.
func getAuditTile() string {
	if _cfg == nil || !_cfg.Git.Enable {
		return _empty
	}
	var s strings.Builder
	s.WriteString("<div class=\"backup-section audit-tile\"><b>BorgConfigAUDIT</b> <span class=\"member-meta\">Module:Git:CommitHistory [ Review recent backup changes ]</span>")
	s.WriteString("<div class=\"tile-actions\">")
	for _, r := range _auditRangeLabels {
		s.WriteString("<a href=\"/audit?range=")
		s.WriteString(r.slug)
		s.WriteString("\" class=\"btn btn-force\" target=\"_blank\">[ ")
		s.WriteString(r.label)
		s.WriteString(" ]</a>")
	}
	s.WriteString("</div>")
	s.WriteString("</div>")
	return s.String()
}

// getAuditHandler serves the audit page. It accepts a single ?range= query
// parameter (24h / 7d / 1m) and renders the commit history for that window.
// An unknown or missing range falls back to the default. The page is a
// standalone document (own head/nav/footer) so it can be opened in a tab.
func getAuditHandler() http.Handler {
	h := func(r http.ResponseWriter, q *http.Request) {
		r = headHTML(r)
		switch q.Method {
		case "GET":
			writeTransportCompressedPage(getAuditHTML(q.URL.Query().Get("range"), q), r, q, true)
		default:
			http.Error(r, "Error: Method Not Allowed (405) ["+q.Method+"]", http.StatusMethodNotAllowed)
		}
	}
	return http.HandlerFunc(h)
}

// getAuditHTML assembles the full audit page document for the given range
// slug (validated + defaulted via auditRangeSlug).
func getAuditHTML(rangeParam string, q *http.Request) string {
	rangeSlug := auditRangeSlug(rangeParam)
	var s strings.Builder
	s.WriteString(_htmlStart)
	s.WriteString(_headStatic)
	s.WriteString(_bodyStart)
	s.WriteString(getBodyHead(q))
	s.WriteString(getAuditNavi(rangeSlug))
	s.WriteString(renderAuditPage(_cfg, rangeSlug, q))
	s.WriteString(_bodyFooter)
	s.WriteString(_bodyEnd)
	s.WriteString(_htmlEnd)
	return s.String()
}

// auditRangeSlug validates the incoming ?range= value against the known set
// and returns the default when it is missing or unknown.
func auditRangeSlug(v string) string {
	if _, ok := _auditRanges[v]; ok {
		return v
	}
	return _auditDefaultRange
}

// getAuditNavi is the top navigation for the audit page. It links back to the
// hive index, exposes the same external monitoring links as the index page,
// and renders the three range buttons with the active one highlighted.
func getAuditNavi(active string) string {
	var s strings.Builder
	s.WriteString("<nav>")
	s.WriteString("<a href=\"/\"><button>[ &larr; Hive Index ]</button></a>")
	for _, r := range _auditRangeLabels {
		cls := ""
		if r.slug == active {
			cls = " class=\"audit-active\""
		}
		s.WriteString("<a href=\"/audit?range=")
		s.WriteString(r.slug)
		s.WriteString("\"><button")
		s.WriteString(cls)
		s.WriteString(">[ ")
		s.WriteString(r.label)
		s.WriteString(" ]</button></a>")
	}
	s.WriteString(getNavi())
	s.WriteString("</nav>")
	return s.String()
}

// renderAuditPage builds the audit body: a summary header (range, commit
// count, window boundaries), then the per-commit list. A nil config (httpd
// not armed yet, e.g. in tests) collapses to a placeholder. When git is
// disabled the page reports that the feature needs OPN_GIT_ENABLE.
func renderAuditPage(config *OPNCall, rangeSlug string, q *http.Request) string {
	admin := q != nil && authIsAdmin(q)
	if config == nil {
		return "<div class=\"dashboard\"><h2>BorgConfigAUDIT</h2><div class=\"dash-row\"><span class=\"dash-value dash-muted\">awaiting config</span></div></div>"
	}
	if !config.Git.Enable {
		return "<div class=\"dashboard\"><h2>BorgConfigAUDIT &middot; Git Commit History</h2><div class=\"dash-row\"><span class=\"dash-value dash-muted\">git management disabled (OPN_GIT_ENABLE unset), no commit history to audit</span></div></div>"
	}
	window := _auditRanges[rangeSlug]
	label := auditRangeLabel(rangeSlug)
	since := time.Now().Add(-window)
	commits, truncated, err := gatherAuditCommits(config, since)
	if err != nil {
		return "<div class=\"dashboard\"><h2>BorgConfigAUDIT &middot; Git Commit History &middot; " + html.EscapeString(label) + "</h2><div class=\"dash-row\"><span class=\"dash-value dash-err\">" + html.EscapeString(err.Error()) + "</span></div></div>"
	}
	// Sync the approval ledger with the displayed commits so historical
	// security-relevant commits that predate the ledger feature (or whose
	// Ollama tag was authored before tracking was wired in) are tracked.
	// Without this the approve-all button counts only commits the ledger
	// already knows about and shows 0 even when the page renders approve
	// buttons for untracked medium/high/critical commits. The sync writes to
	// the ledger database and is therefore restricted to authenticated
	// admin sessions — an unauthenticated monitoring GET stays read-only.
	if admin {
		syncAuditCommitsToLedger(config, commits)
	}
	var s strings.Builder
	s.WriteString("<div class=\"dashboard audit-page\"><div class=\"audit-page-head\">")
	s.WriteString("<h2>BorgConfigAUDIT &middot; Git Commit History &middot; ")
	s.WriteString(html.EscapeString(label))
	s.WriteString("</h2>")
	s.WriteString(renderAuditApproveAllButton(rangeSlug, admin))
	s.WriteString("</div>")
	s.WriteString("<p class=\"cfg-intro\">Detailed git commit log for the backup storage repository. Each entry lists the commit hash, author, date, message, file-change stats and the full unified diff with syntax highlighting. Window: since ")
	s.WriteString(html.EscapeString(since.UTC().Format(time.RFC3339)))
	s.WriteString(" (")
	s.WriteString(strconv.Itoa(len(commits)))
	s.WriteString(" commits).</p>")
	if truncated {
		s.WriteString("<p class=\"cfg-intro\"><span class=\"dash-warn\">Listing stops at ")
		s.WriteString(strconv.Itoa(_auditCap))
		s.WriteString(" commits; older commits in this window are not shown and are not part of the summary above. Narrow the window to review them.</span></p>")
	}
	if len(commits) == 0 {
		s.WriteString("<div class=\"audit-empty\"><span class=\"dash-muted\">no commits in the selected window</span></div>")
	} else {
		s.WriteString(renderAuditThreatDashboard(commits))
		s.WriteString(renderAuditCommits(commits, rangeSlug, admin))
	}
	s.WriteString("</div>")
	s.WriteString(_auditFilterScript)
	return s.String()
}

// _auditFilterScript is the small client-side controller that turns the
// threat-level dashboard cards into click-to-filter toggles for the commit
// timeline below. Clicking a card toggles the visibility of the matching
// commits (identified by the data-sev attribute injected by
// renderAuditCommits) without reordering them, so the chronological order is
// preserved. The reset button restores the full timeline. The script is
// idempotent: it re-binds on each page load and never touches commits that
// lack the dashboard.
const _auditFilterScript = `<script>
(function(){
  var dash=document.getElementById('audit-threat-dash');
  var list=document.getElementById('audit-list');
  if(!dash||!list)return;
  var cards=Array.prototype.slice.call(dash.querySelectorAll('.atd-card'));
  var commits=Array.prototype.slice.call(list.querySelectorAll('.audit-commit'));
  var reset=document.getElementById('atd-reset');
  function apply(){
    var active=cards.filter(function(c){return c.getAttribute('data-active')==='true';}).map(function(c){return c.getAttribute('data-sev');});
    var all=active.length===cards.length||active.length===0;
    commits.forEach(function(co){
      var sev=co.getAttribute('data-sev')||'none';
      co.classList.toggle('sev-hidden',!all&&active.indexOf(sev)===-1);
    });
  }
  cards.forEach(function(card){
    card.addEventListener('click',function(){
      var on=card.getAttribute('data-active')==='true';
      card.setAttribute('data-active',on?'false':'true');
      apply();
    });
  });
  if(reset){reset.addEventListener('click',function(){
    cards.forEach(function(c){c.setAttribute('data-active','true');});
    apply();
  });}
  apply();
})();
</script>`

// auditRangeLabel returns the human-readable label for a range slug.
func auditRangeLabel(slug string) string {
	for _, r := range _auditRangeLabels {
		if r.slug == slug {
			return r.label
		}
	}
	return slug
}

// auditCommit is the rendered view of a single commit on the audit page.
type auditCommit struct {
	hash      string // short hash
	fullHash  string // full 40-char git commit hash (used for the approval ledger)
	author    string
	email     string
	when      time.Time
	message   string
	files     int
	additions int
	deletions int
	diff      string // raw unified diff text (already truncated to cap)
	diffBytes int
	truncated bool
}

// gatherAuditCommits walks the storage repo git log filtered by since and
// returns the matching commits (newest first) with their diff against the
// immediate parent. The walk is bounded by _auditCap so a huge history within
// the window never stalls the page. It does not call os.Chdir; the repo is
// opened directly against config.Path so it is safe to run from the httpd
// goroutine concurrently with the backup workers.
func gatherAuditCommits(config *OPNCall, since time.Time) (commits []auditCommit, truncated bool, err error) {
	repo, err := git.PlainOpen(config.Path)
	if err != nil {
		if errors.Is(err, git.ErrRepositoryNotExists) {
			return nil, false, errors.New("repository not initialised")
		}
		return nil, false, err
	}
	head, err := repo.Head()
	if err != nil {
		// An unborn HEAD (no commits yet) is the only benign Head() failure.
		// Surface every other error (corrupt ref, I/O) instead of silently
		// rendering an empty page.
		if !errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil, false, err
		}
		return nil, false, nil
	}
	sinceUTC := since.UTC()
	iter, err := repo.Log(&git.LogOptions{
		From:  head.Hash(),
		Since: &sinceUTC,
	})
	if err != nil {
		return nil, false, err
	}
	defer iter.Close()
	for {
		c, err := iter.Next()
		if err != nil {
			// Only io.EOF ends the log walk; any other error (object store
			// failure) must surface so the window is not silently truncated.
			if !errors.Is(err, io.EOF) {
				return nil, false, err
			}
			break
		}
		if len(commits) >= _auditCap {
			// one more commit exists in the window: the listing is cut
			truncated = true
			break
		}
		ac, err := buildAuditCommit(c)
		if err != nil {
			// A single unreadable commit should never blank the whole page;
			// surface a minimal stub so the operator sees the gap.
			ac = auditCommit{
				hash:     shortHash(c.Hash.String()),
				fullHash: c.Hash.String(),
				author:   safeAuthorName(c.Author),
				email:    c.Author.Email,
				when:     c.Author.When,
				message:  "[unreadable commit: " + err.Error() + "]",
				diff:     "",
			}
		}
		commits = append(commits, ac)
	}
	return commits, truncated, nil
}

// buildAuditCommit renders a single go-git commit into an auditCommit view:
// it pulls the file-change stats and the unified diff against the commit's
// first parent. The diff is capped at _auditDiffCap bytes; an over-long diff
// is truncated with a visible marker so the operator knows it was clipped.
// A root commit (no parent) yields a diff of the whole initial tree
// rendered as additions.
func buildAuditCommit(c *object.Commit) (auditCommit, error) {
	ac := auditCommit{
		hash:     shortHash(c.Hash.String()),
		fullHash: c.Hash.String(),
		author:   safeAuthorName(c.Author),
		email:    c.Author.Email,
		when:     c.Author.When,
		message:  strings.TrimSpace(c.Message),
	}
	stats, err := c.Stats()
	if err == nil {
		ac.files = len(stats)
		for _, fs := range stats {
			ac.additions += fs.Addition
			ac.deletions += fs.Deletion
		}
	}
	diff, truncated, err := commitDiffText(c)
	if err != nil {
		return ac, err
	}
	ac.diff = diff
	ac.diffBytes = len(diff)
	ac.truncated = truncated
	return ac, nil
}

// commitDiffText returns the unified diff from the commit's first parent to
// the commit itself (old -> new), so that removed lines carry "-" and added
// lines carry "+", matching the conventional `git diff parent child`
// direction. A root commit (no parent) is diffed from the real empty tree so
// the whole initial import is rendered as additions. The output is capped at
// _auditDiffCap bytes; when it overflows the tail is dropped and a truncation
// marker is appended so the audit page can flag it.
func commitDiffText(c *object.Commit) (string, bool, error) {
	parents := c.ParentHashes
	if len(parents) == 0 {
		// Root commit: diff from an empty tree to the commit tree so the
		// whole initial import is rendered as additions. A zero-value
		// object.Tree is handled safely by go-git's merkletrie (its root
		// node yields no children), so the canonical empty tree does not
		// need to be present in the object store.
		ctree, err := c.Tree()
		if err != nil {
			return "", false, err
		}
		patch, err := (&object.Tree{}).Patch(ctree)
		if err != nil {
			return "", false, err
		}
		diff := patch.String()
		return capDiff(diff)
	}
	parent, perr := c.Parents().Next()
	if perr != nil {
		return "", false, perr
	}
	// parent.Patch(c) diffs old -> new, so removed content is "-" and
	// added content is "+". The former c.Patch(parent) reversed the
	// direction, showing additions as deletions and vice versa.
	patch, err := parent.Patch(c)
	if err != nil {
		return "", false, err
	}
	diff := patch.String()
	return capDiff(diff)
}

// capDiff truncates a unified diff to _auditDiffCap bytes without splitting
// a multi-byte UTF-8 rune at the cut point, and appends a visible truncation
// marker when it overflows.
func capDiff(diff string) (string, bool, error) {
	if len(diff) <= _auditDiffCap {
		return diff, false, nil
	}
	return truncateUTF8(diff, _auditDiffCap) + "\n--- DIFF TRUNCATED ---\n", true, nil
}

// shortHash returns the 7-character short form of a git hash.
func shortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// safeAuthorName returns a non-empty author name, falling back to the email
// local-part when the name is empty (go-git allows empty names).
func safeAuthorName(s object.Signature) string {
	if s.Name != "" {
		return s.Name
	}
	if s.Email != "" {
		return s.Email
	}
	return "(unknown)"
}

// auditDisplayAuthor returns the author name shown in the audit page header.
// When the commit carries an Ollama headline but the recorded git author is
// still the static OPNBORG-AUTO-COMMIT handle (commits made before the
// headline-derived author feature, or a model response the author extraction
// did not recognise), the headline is shown instead so the audit log surfaces
// the change at a glance. Commits without an Ollama headline keep the
// recorded git author name unchanged.
func auditDisplayAuthor(c auditCommit) string {
	if c.author == _authorName {
		if name := authorFromCommitMessage(c.message); name != "" {
			return name
		}
	}
	return c.author
}

// _auditTagRe parses the trailing "tag: <severity>[, <flag>]" line the
// Ollama security-audit prompt instructs the model to emit (and that opnborg
// also writes verbatim for unifi-autobackup commits). The severity is one of
// low / medium / high / critical; the optional ", <flag>" suffix carries a
// secondary classifier. Two flags are recognised today: "needs-review"
// flags a commit a human should inspect before it ships, and "backup"
// marks a routine Unifi autoBackup rotation with no security impact. The
// line may appear at the end of an Ollama-assisted commit body or, for
// plain commits, anywhere in the message.
var _auditTagRe = regexp.MustCompile(`^[Tt][Aa][Gg]:\s*([a-zA-Z]+)\s*(?:,\s*([a-zA-Z-]+))?\s*$`)

// _auditTagEmphasisCutset lists the markdown emphasis and code characters
// the lenient tag-line fallback strips from both ends of a candidate line
// before matching it against _auditTagRe. Models occasionally wrap the tag
// line in bold/italic/underline or backtick code spans despite the prompt
// forbidding it; stripping these lets opnborg still recover the severity.
const _auditTagEmphasisCutset = "*_`~"

// matchAuditTagLine tests a single line against the tag-line contract. The
// strict pass (_auditTagRe on the trimmed line) is always applied. When
// allowLoose is true and the strict pass misses, leading/trailing markdown
// emphasis characters are stripped before retrying _auditTagRe, so lines
// such as "**tag: low**", "*tag: medium, needs-review*", "__tag: high__",
// or "`tag: critical`" still classify. The regex submatches (severity +
// optional flag) are returned, or nil when the line is not a tag line.
func matchAuditTagLine(line string, allowLoose bool) []string {
	trimmed := strings.TrimSpace(line)
	if m := _auditTagRe.FindStringSubmatch(trimmed); m != nil {
		return m
	}
	if !allowLoose {
		return nil
	}
	stripped := strings.Trim(trimmed, _auditTagEmphasisCutset)
	if stripped == trimmed {
		return nil
	}
	return _auditTagRe.FindStringSubmatch(stripped)
}

// lastThirdLines returns the trailing third of msg by line count, ensuring
// at least one line is returned for short messages. The lenient tag-line
// fallback scan is restricted to this tail so a "tag:" mention embedded in
// the analysis body never produces a false-positive classification.
func lastThirdLines(msg string) string {
	lines := strings.Split(msg, "\n")
	n := len(lines)
	start := n - n/3
	if start >= n {
		start = n - 1
	}
	return strings.Join(lines[start:], "\n")
}

// findAuditTagLine locates the security-impact "tag:" line in a commit
// message. It first scans every line with the strict _auditTagRe. When that
// fails it falls back to a lenient scan of the last third of the message
// that tolerates markdown emphasis wrapping (**tag: low**, *tag: low*,
// __tag: high__, `tag: critical`, etc.) by stripping leading/trailing
// emphasis characters before matching. The fallback is restricted to the
// tail so a "tag:" mention in the body never produces a false positive. It
// returns the regex submatches (severity + optional flag) or nil when no
// tag is found.
func findAuditTagLine(msg string) []string {
	if msg == "" {
		return nil
	}
	for line := range strings.SplitSeq(msg, "\n") {
		if m := matchAuditTagLine(line, false); m != nil {
			return m
		}
	}
	tail := lastThirdLines(msg)
	for line := range strings.SplitSeq(tail, "\n") {
		if m := matchAuditTagLine(line, true); m != nil {
			return m
		}
	}
	return nil
}

// _auditSeverities is the ordered threat-level catalogue the audit dashboard
// renders as the categorisation map. Each entry carries the machine key (as
// written by the model in the tag: line), the emoji glyph used as the modern
// logo, the human label, the one-line description, and the CSS class token that
// drives the card / badge / summary styling. The order is highest-severity
// first so the dashboard reads top-down by risk.
var _auditSeverities = []struct {
	key   string
	emoji string
	label string
	desc  string
	css   string
}{
	{"critical", "☠️", "Critical", "key control removed or sensitive service exposed", "sev-critical"},
	{"high", "🚨", "High", "attack surface broadened or hardening weakened", "sev-high"},
	{"medium", "⚠️", "Medium", "bounded hardening or exposure change", "sev-medium"},
	{"low", "✅", "Low", "routine change, no security impact", "sev-low"},
	{"none", "ℹ️", "Untagged", "no AI security tag in commit message", "sev-none"},
}

// hasAuditTagLine reports whether msg carries a trailing "tag:" severity
// line, the marker opnborg (and the Ollama security-audit prompt) writes on
// every AI-authored commit message. It is the signal that distinguishes an
// Ollama-assisted commit (whose headline may be reused as the commit author
// name) from a plain manual commit or the static default message. The
// detection uses findAuditTagLine, which first scans every line for the
// strict "tag:" form and, when that misses, falls back to a lenient scan
// of the last third of the message that tolerates markdown emphasis
// wrapping (**tag: low**, *tag: medium*, etc.) the model sometimes emits
// despite the prompt forbidding it.
func hasAuditTagLine(msg string) bool {
	return findAuditTagLine(msg) != nil
}

// auditTag extracts the security-impact tag from a commit message. It uses
// findAuditTagLine, which scans every line for the strict "tag:" form and,
// when that misses, falls back to a lenient scan of the last third of the
// message that tolerates markdown emphasis wrapping (**tag: low**, etc.)
// before normalising the severity to one of the known keys (low / medium /
// high / critical). An unknown severity or no tag line yields
// ("none", false, false). The needsReview flag is true when the
// ", needs-review" suffix is present; the backup flag is true when the
// ", backup" suffix is present (used by unifi-autobackup commits to mark a
// routine Unifi backup rotation).
func auditTag(msg string) (severity string, needsReview, backup bool) {
	m := findAuditTagLine(msg)
	if m == nil {
		return "none", false, false
	}
	sev := strings.ToLower(m[1])
	flag := strings.ToLower(strings.TrimSpace(m[2]))
	nr := flag == "needs-review"
	bk := flag == "backup"
	known := false
	for _, s := range _auditSeverities {
		if s.key == sev {
			known = true
			break
		}
	}
	if !known {
		sev = "none"
	}
	return sev, nr, bk
}

// _auditPerformerRe extracts the admin account that authored a configuration
// change from the OPNsense config.xml revision block embedded in a backup
// diff. The revision block carries the identity of the operator who last
// applied a change on the appliance as <revision><username>NAME@HOST</username>
// ...</revision>. <username> is the first child of <revision>, so the pattern
// anchors on the opening <revision> tag to avoid matching <username> elements
// elsewhere in the config (proxy auth, monitoring agents). The match is run
// over the reconstructed new-version content (see extractPerformerFromDiff),
// so it tolerates the revision block being split across context and added
// diff lines.
var _auditPerformerRe = regexp.MustCompile(
	`<revision>\s*<username>([^<]+)</username>`,
)

// _auditPerformerLineRe matches the synthetic "change-performed-by:" line the
// audit renderer appends after the security-impact "tag:" line. It is matched
// on the HTML-escaped message body, so the colon and dash are literal. The
// captured group holds the comma-separated admin identities.
var _auditPerformerLineRe = regexp.MustCompile(`^[Cc]hange-performed-by:\s*(.+)$`)

// extractPerformerFromDiff reconstructs the new-version file content from a
// unified diff and returns the admin account(s) recorded in the OPNsense
// revision block, deduplicated and joined with ", ". The revision block
// records the operator who last applied a change on the appliance, so it is
// the authoritative source for "who performed the audited change".
//
// Reconstruction: context lines and added ("+") lines contribute to the new
// content; deleted ("-") lines and diff meta lines (file headers, hunk
// markers, etc.) are dropped. This lets the <revision>...<username> pattern
// match even when the <revision> opening tag is a context line (unchanged)
// and only the <username> value was rewritten, which is the common case for
// an OPNsense backup diff. An empty string is returned when no revision
// username can be recovered (e.g. binary-only commits, root commits, or diffs
// where the revision block was not touched).
func extractPerformerFromDiff(diff string) string {
	if diff == "" {
		return ""
	}
	var b strings.Builder
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case line == "":
			b.WriteByte('\n')
		case strings.HasPrefix(line, "diff --git"),
			strings.HasPrefix(line, "index "),
			strings.HasPrefix(line, "--- "),
			strings.HasPrefix(line, "+++"),
			strings.HasPrefix(line, "@@"),
			strings.HasPrefix(line, "\\ "),
			strings.HasPrefix(line, "new file"),
			strings.HasPrefix(line, "deleted file"),
			strings.HasPrefix(line, "old mode"),
			strings.HasPrefix(line, "new mode"),
			strings.HasPrefix(line, "similarity "),
			strings.HasPrefix(line, "rename "),
			strings.HasPrefix(line, "copy "):
			// diff meta line: not part of the file content.
		case strings.HasPrefix(line, "-"):
			// deleted line: excluded from the new version.
		case strings.HasPrefix(line, "+"):
			b.WriteString(line[1:])
			b.WriteByte('\n')
		default:
			// context line: the leading char is a space; strip it so
			// the reconstructed content reads like the source file.
			if strings.HasPrefix(line, " ") {
				b.WriteString(line[1:])
			} else {
				b.WriteString(line)
			}
			b.WriteByte('\n')
		}
	}
	content := b.String()
	if content == "" {
		return ""
	}
	seen := make(map[string]struct{})
	var out []string
	for _, m := range _auditPerformerRe.FindAllStringSubmatch(content, -1) {
		v := strings.TrimSpace(m[1])
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// auditSeverityClass maps a severity key to its CSS class token. An unknown
// key resolves to the "none" bucket so the audit page always renders a valid
// class.
func auditSeverityClass(severity string) string {
	for _, s := range _auditSeverities {
		if s.key == severity {
			return s.css
		}
	}
	return "sev-none"
}

// renderAuditThreatDashboard renders the interactive animated summary
// dashboard shown at the head of the audit page. It tallies the commits by
// security severity (derived from the tag: line of each commit message),
// renders a compact threat-level categorisation map (emoji + label + count +
// animated bar), and exposes the matrix as click-to-filter buttons so an
// operator can isolate a threat class without leaving the chronological
// commit order. The counts include every commit in the window, including
// untagged ones, so the dashboard always sums to the total commit count.
func renderAuditThreatDashboard(commits []auditCommit) string {
	counts := make(map[string]int, len(_auditSeverities))
	review := 0
	backup := 0
	for _, c := range commits {
		sev, nr, bk := auditTag(c.message)
		counts[sev]++
		if nr {
			review++
		}
		if bk {
			backup++
		}
	}
	total := len(commits)
	var s strings.Builder
	s.WriteString("<section class=\"audit-threat-dash\" id=\"audit-threat-dash\">")
	s.WriteString("<div class=\"atd-head\">")
	s.WriteString("<div class=\"atd-title\"><span class=\"atd-title-emoji\">🛡️</span><span>Security Threat Level Summary</span></div>")
	s.WriteString("<div class=\"atd-sub\">AI-triaged commit risk distribution &middot; click a threat class to filter the timeline</div>")
	s.WriteString("</div>")
	s.WriteString("<div class=\"atd-grid\">")
	for _, sv := range _auditSeverities {
		n := counts[sv.key]
		pct := 0
		if total > 0 {
			pct = int(math.Round(float64(n) * 100 / float64(total)))
		}
		s.WriteString("<button type=\"button\" class=\"atd-card ")
		s.WriteString(sv.css)
		s.WriteString("\" data-sev=\"")
		s.WriteString(sv.key)
		s.WriteString("\" data-active=\"true\" title=\"Click to toggle ")
		s.WriteString(sv.label)
		s.WriteString(" commits in the timeline\">")
		s.WriteString("<span class=\"atd-card-emoji\">")
		s.WriteString(sv.emoji)
		s.WriteString("</span>")
		s.WriteString("<span class=\"atd-card-label\">")
		s.WriteString(sv.label)
		s.WriteString("</span>")
		s.WriteString("<span class=\"atd-card-count\">")
		s.WriteString(strconv.Itoa(n))
		s.WriteString("</span>")
		s.WriteString("<span class=\"atd-card-desc\">")
		s.WriteString(html.EscapeString(sv.desc))
		s.WriteString("</span>")
		s.WriteString("<span class=\"atd-card-bar\"><i style=\"width:")
		s.WriteString(strconv.Itoa(pct))
		s.WriteString("%\"></i></span>")
		s.WriteString("</button>")
	}
	s.WriteString("</div>")
	s.WriteString("<div class=\"atd-footer\">")
	s.WriteString("<div class=\"atd-total\"><span class=\"atd-total-n\">")
	s.WriteString(strconv.Itoa(total))
	s.WriteString("</span><span class=\"atd-total-l\">commits in window</span></div>")
	if review > 0 {
		s.WriteString("<div class=\"atd-review\"><span class=\"atd-review-emoji\">👀</span><span><b>")
		s.WriteString(strconv.Itoa(review))
		s.WriteString("</b> flagged <i>needs-review</i></span></div>")
	}
	if backup > 0 {
		s.WriteString("<div class=\"atd-backup\"><span class=\"atd-backup-emoji\">💾</span><span><b>")
		s.WriteString(strconv.Itoa(backup))
		s.WriteString("</b> Unifi <i>backup</i> rotation</span></div>")
	}
	s.WriteString("<div class=\"atd-legend\"><span class=\"atd-legend-pill sev-critical\">☠️ critical</span><span class=\"atd-legend-pill sev-high\">🚨 high</span><span class=\"atd-legend-pill sev-medium\">⚠️ medium</span><span class=\"atd-legend-pill sev-low\">✅ low</span><span class=\"atd-legend-pill sev-none\">ℹ️ untagged</span></div>")
	s.WriteString("<button type=\"button\" class=\"atd-reset\" id=\"atd-reset\" title=\"Show all commits in the timeline\">↺ reset filter</button>")
	s.WriteString("</div>")
	s.WriteString("</section>")
	return s.String()
}

// auditBadgeHTML renders the inline threat-level badge for a single commit
// summary header. The badge carries the severity emoji, the label, the
// needs-review flag (when set), and the backup flag (when set, marking a
// routine Unifi autoBackup rotation). An empty severity (the "none" bucket)
// renders a muted "untagged" chip so every commit carries a visible threat
// class.
func auditBadgeHTML(severity string, needsReview, backup bool) string {
	var emoji, label, cls string
	for _, sv := range _auditSeverities {
		if sv.key == severity {
			emoji = sv.emoji
			label = sv.label
			cls = sv.css
			break
		}
	}
	if cls == "" {
		emoji = "ℹ️"
		label = "Untagged"
		cls = "sev-none"
	}
	var s strings.Builder
	s.WriteString("<span class=\"audit-sev-badge ")
	s.WriteString(cls)
	s.WriteString("\" data-sev=\"")
	s.WriteString(html.EscapeString(severity))
	s.WriteString("\">")
	s.WriteString("<span class=\"audit-sev-emoji\">")
	s.WriteString(emoji)
	s.WriteString("</span>")
	s.WriteString("<span class=\"audit-sev-label\">")
	s.WriteString(label)
	s.WriteString("</span>")
	if needsReview {
		s.WriteString("<span class=\"audit-sev-review\" title=\"human review recommended\">👀</span>")
	}
	if backup {
		s.WriteString("<span class=\"audit-sev-backup\" title=\"Unifi autoBackup rotation\">💾</span>")
	}
	s.WriteString("</span>")
	return s.String()
}

// renderAuditApprovalControl renders the per-commit approval control for the
// BorgConfigAUDIT page. For commits whose Ollama security-impact tag is above
// low/none/backup (medium / high / critical) the control is either:
//   - an "approve" button (a POST form targeting /approve?hash=<full>) when
//     the commit is not yet approved, or
//   - an "approved" attribute box showing the approval timestamp and the
//     operator identity (source IP, Remote-User) recorded at approval time,
//     so an operator can see at a glance that the change was reviewed and
//     signed off. Once approved the approve button is gone entirely.
//
// In monitoring mode (admin=false) with credentials armed the approve button
// is replaced by a locked hint that opens the auth info dialog, matching the
// greyed-out download buttons and diff details; the POST endpoint itself is
// additionally gated by requireAdmin.
//
// rangeSlug is used in the approve form's redirect so the operator lands back
// on the same audit range.
//
// Commits whose tag is low, none, or a plain Unifi backup rotation render no
// approval control: they are not tracked in the ledger.
func renderAuditApprovalControl(c auditCommit, severity, rangeSlug string, admin bool) string {
	if !isSecurityRelevantTag(severity) || c.fullHash == "" {
		return ""
	}
	if !admin {
		var b strings.Builder
		b.WriteString("<button type=\"button\" class=\"btn btn-approve approve-locked\" title=\"approvals require admin authentication \u2014 authenticate to unlock\" onclick=\"showAuthInfoDialog('approval actions require admin authentication, please authenticate')\">")
		b.WriteString("<span class=\"approve-emoji\">\u2705</span> approve \u128274")
		b.WriteString("</button>")
		return b.String()
	}
	st, ok := approvalGet(_cfg, c.fullHash)
	if !ok {
		// The ledger is unavailable or the query failed: render a degraded box
		// so the operator knows the approval state could not be read rather
		// than being silently shown as unapproved.
		return "<span class=\"meta-approved\" title=\"approval state unavailable (ledger read failed)\"><span class=\"meta-label\">approval state unknown</span></span>"
	}
	if st.approved {
		var tip strings.Builder
		tip.WriteString("Approved: ")
		if !st.trueTimestamp.IsZero() {
			tip.WriteString(html.EscapeString(st.trueTimestamp.UTC().Format("2006-01-02 15:04:05 Z07:00")))
		} else {
			tip.WriteString("yes")
		}
		if who := approvalOperatorLabel(st); who != "" {
			tip.WriteString(" ")
			tip.WriteString(html.EscapeString(who))
		}
		var b strings.Builder
		b.WriteString("<span class=\"meta-approved\" title=\"security-impact approval recorded in the approval ledger\n")
		b.WriteString(tip.String())
		b.WriteString("\">")
		b.WriteString("<span class=\"meta-label\">approved</span>")
		b.WriteString("</span>")
		return b.String()
	}
	var b strings.Builder
	b.WriteString("<form class=\"approve-form\" method=\"post\" action=\"approve?hash=")
	b.WriteString(html.EscapeString(c.fullHash))
	b.WriteString("&range=")
	b.WriteString(html.EscapeString(rangeSlug))
	b.WriteString("\">")
	b.WriteString("<button type=\"submit\" class=\"btn btn-approve\" title=\"mark this security-impacting commit as reviewed and approved\">")
	b.WriteString("<span class=\"approve-emoji\">\u2705</span> approve")
	b.WriteString("</button>")
	b.WriteString("</form>")
	return b.String()
}

// approvalOperatorLabel renders a compact one-line label of the operator who
// approved a commit, from the approval state recorded in the ledger. It
// prefers the Remote-User authenticated identity, falls back to the source IP,
// and appends the X-Forwarded-For chain when present. An empty label means no
// operator identity was recorded (e.g. an approval made before the source
// capture was wired in).
func approvalOperatorLabel(st approvalState) string {
	who := st.remoteUser
	if who == "" {
		who = st.sourceIP
	}
	if who == "" {
		return ""
	}
	if st.xForwardedFor != "" {
		who += " (xff: " + st.xForwardedFor + ")"
	}
	return "by " + who
}

// renderAuditApproveAllButton renders the "approve all" button floated to the
// top-right corner of every audit page. The button is a POST form targeting
// /approve-all?range=<range>; it marks every pending tracked commit as
// approved in one shot. The button label carries the current pending count so
// an operator can see at a glance how many approvals are outstanding. When no
// approvals are pending the button is still rendered (disabled) so the
// operator knows the feature exists and the ledger is empty. In monitoring
// mode with credentials armed the button renders as a locked hint instead.
func renderAuditApproveAllButton(rangeSlug string, admin bool) string {
	if _cfg == nil || !_cfg.Git.Enable {
		return ""
	}
	if !admin {
		return "<button type=\"button\" class=\"btn btn-approve-all\" disabled title=\"approvals require admin authentication \u2014 authenticate to unlock\">approve all \u128274</button>"
	}
	pending := approvalPendingCount(_cfg)
	var b strings.Builder
	b.WriteString("<form class=\"approve-all-form\" method=\"post\" action=\"approve-all?range=")
	b.WriteString(html.EscapeString(rangeSlug))
	b.WriteString("\">")
	if pending <= 0 {
		b.WriteString("<button type=\"submit\" class=\"btn btn-approve-all\" disabled title=\"no pending security-impact approvals\">")
		b.WriteString("approve all (0)")
		b.WriteString("</button>")
	} else {
		b.WriteString("<button type=\"submit\" class=\"btn btn-approve-all\" title=\"mark every pending security-impacting commit as reviewed and approved\">")
		b.WriteString("approve all (")
		b.WriteString(strconv.Itoa(pending))
		b.WriteString(")")
		b.WriteString("</button>")
	}
	b.WriteString("</form>")
	return b.String()
}

// highlightAuditTagLine wraps the trailing security-impact "tag:" line and the
// synthetic "change-performed-by:" line (appended by renderAuditCommits from
// the OPNsense revision block in the diff) in highlight spans so the
// security-impact classification and the admin account that performed the
// change stand out from the surrounding analysis prose. The "tag:" line is
// wrapped in a severity-class span; the "change-performed-by:" line is wrapped
// in an "audit-performer-line" span. All other lines pass through unchanged
// (already HTML-escaped by the caller). The strict "tag:" form is matched on
// every line; the lenient, markdown-emphasis-tolerant form is matched only in
// the last third of the message to avoid highlighting a "tag:" mention in the
// body. The "change-performed-by:" line is matched anywhere in the message
// since it is only ever appended by the renderer and never authored by the
// model, so a body mention cannot produce a false positive.
func highlightAuditTagLine(body string) string {
	if body == "" {
		return ""
	}
	lines := strings.Split(body, "\n")
	n := len(lines)
	tailStart := n - n/3
	if tailStart >= n {
		tailStart = n - 1
	}
	for i, line := range lines {
		allowLoose := i >= tailStart
		m := matchAuditTagLine(line, allowLoose)
		if m != nil {
			sev := strings.ToLower(m[1])
			cls := auditSeverityClass(sev)
			lines[i] = "<span class=\"audit-tag-line " + cls + "\">" + line + "</span>"
			continue
		}
		if _auditPerformerLineRe.MatchString(line) {
			lines[i] = "<span class=\"audit-performer-line\">" + line + "</span>"
		}
	}
	return strings.Join(lines, "\n")
}

// renderAuditCommits emits the per-commit list HTML. Each commit is a
// collapsible <details> card carrying the header (hash, author, date, file
// stats), the commit message, and the syntax-highlighted unified diff.
// rangeSlug is threaded through so the per-commit approve forms redirect back
// to the same audit range without a shared mutable global (two concurrent
// audit requests with different ?range= values would otherwise cross-wire
// each other's forms).
func renderAuditCommits(commits []auditCommit, rangeSlug string, admin bool) string {
	var s strings.Builder
	budget := _auditPageDiffBudget
	s.WriteString("<div class=\"audit-list\" id=\"audit-list\">")
	for _, c := range commits {
		severity, needsReview, backup := auditTag(c.message)
		sevClass := auditSeverityClass(severity)
		s.WriteString("<details class=\"audit-commit ")
		s.WriteString(sevClass)
		s.WriteString("\" data-sev=\"")
		s.WriteString(html.EscapeString(severity))
		s.WriteString("\">")
		s.WriteString("<summary class=\"audit-commit-head\">")
		s.WriteString("<span class=\"audit-hash\">")
		s.WriteString(html.EscapeString(c.hash))
		s.WriteString("</span>")
		s.WriteString("<span class=\"audit-author\">")
		s.WriteString(html.EscapeString(auditDisplayAuthor(c)))
		s.WriteString("</span>")
		s.WriteString(auditBadgeHTML(severity, needsReview, backup))
		s.WriteString("<span class=\"audit-date\">")
		s.WriteString(html.EscapeString(c.when.UTC().Format("2006-01-02 15:04:05 Z07:00")))
		s.WriteString("</span>")
		s.WriteString("<span class=\"audit-stats\">")
		s.WriteString(strconv.Itoa(c.files))
		s.WriteString(" files &middot; <span class=\"dash-ok\">+")
		s.WriteString(strconv.Itoa(c.additions))
		s.WriteString("</span> <span class=\"dash-err\">-")
		s.WriteString(strconv.Itoa(c.deletions))
		s.WriteString("</span></span>")
		s.WriteString(renderAuditApprovalControl(c, severity, rangeSlug, admin))
		s.WriteString("</summary>")
		// Append a synthetic "change-performed-by:" line after the tag line
		// when the diff carries an OPNsense revision block, so the admin
		// account that performed the audited change is surfaced alongside
		// the security-impact classification. The line is highlighted like
		// the tag line by highlightAuditTagLine.
		msg := c.message
		if performer := extractPerformerFromDiff(c.diff); performer != "" && admin {
			msg = strings.TrimRight(msg, "\n") + "\nchange-performed-by: " + performer
		}
		s.WriteString("<pre class=\"audit-message\">")
		s.WriteString(highlightAuditTagLine(html.EscapeString(msg)))
		s.WriteString("</pre>")
		if c.diff == "" {
			s.WriteString("<div class=\"audit-diff-empty\"><span class=\"dash-muted\">no diff (root commit or binary-only changes)</span></div>")
		} else if !admin {
			s.WriteString("<div class=\"audit-diff-locked\" title=\"detailed diff hidden in monitoring mode: authenticate to view source diff\" onclick=\"showAuthInfoDialog('diff details locked in monitoring mode, please authenticate')\"><span class=\"audit-diff-head\">unified diff &#128274; (auth required)</span><div class=\"audit-diff-locked-msg\">source diff details are hidden in monitoring mode &#8212; authenticate to view the full unified diff</div></div>")
		} else if budget <= 0 {
			s.WriteString("<div class=\"audit-diff-empty\"><span class=\"dash-muted\">diff omitted to keep this page light (page budget of ")
			s.WriteString(humanBytes(int64(_auditPageDiffBudget)))
			s.WriteString(" reached) &#8212; open the commit in git for the full diff</span></div>")
		} else {
			// Highlighting wraps every line in a span and escapes the content,
			// so the rendered size is not proportional to the raw size and a
			// fixed multiplier cannot bound the page. Render line by line and
			// stop at the remaining budget instead.
			s.WriteString("<details class=\"audit-diff\"><summary class=\"audit-diff-head\">unified diff")
			if c.truncated {
				s.WriteString(" <span class=\"dash-warn\">[truncated at ")
				s.WriteString(humanBytes(int64(_auditDiffCap)))
				s.WriteString("]</span>")
			}
			s.WriteString("</summary><pre class=\"audit-diff-body\"><code>")
			body, clipped := highlightDiffBudgeted(c.diff, budget)
			if clipped {
				body += "\n<span class=\"dash-warn\">... diff truncated to keep this page light ...</span>"
			}
			budget -= len(body)
			s.WriteString(body)
			s.WriteString("</code></pre></details>")
		}
		s.WriteString("</details>")
	}
	s.WriteString("</div>")
	return s.String()
}

// highlightDiff renders a unified diff text as syntax-highlighted HTML. It
// colorises the diff structure (file headers, hunk markers, +/- lines) and
// applies basic XML syntax highlighting to the content of every line so an
// operator can read OPNsense config.xml diffs at a glance. The input is
// expected to be the raw patch text from go-git; the output is fully
// HTML-escaped and safe to embed.
func highlightDiff(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	var b strings.Builder
	b.Grow(len(text))
	for i, line := range lines {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(highlightDiffLine(line))
	}
	return b.String()
}

// highlightDiffBudgeted renders as much of a unified diff as fits into budget
// rendered bytes and reports whether the tail was dropped. Every line is
// rendered as a complete span, so the cut lands on a line boundary and the
// output is always well-formed HTML. Highlighting wraps each line in a span and
// escapes its content, so the rendered size can be up to ~15x the raw size for
// very short lines: budgeting raw bytes with a fixed multiplier (the previous
// approach) could overshoot the page budget by 2-3x. This function bounds the
// rendered output exactly, at the cost of a single extra pass.
func highlightDiffBudgeted(text string, budget int) (string, bool) {
	if text == "" {
		return "", false
	}
	if budget <= 0 {
		return "", true
	}
	lines := strings.Split(text, "\n")
	var b strings.Builder
	if len(text) < budget {
		b.Grow(len(text))
	} else {
		b.Grow(budget)
	}
	for i, line := range lines {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(highlightDiffLine(line))
		if b.Len() >= budget {
			return b.String(), i < len(lines)-1
		}
	}
	return b.String(), false
}

// highlightDiffLine renders a single diff line with the appropriate diff line
// class and XML syntax tokens highlighted within. It operates on the raw line
// and emits HTML-escaped output so the result is safe to embed.
func highlightDiffLine(line string) string {
	class := diffLineClass(line)
	return "<span class=\"" + class + "\">" + highlightXMLLine(line) + "</span>"
}

// diffLineClass maps a unified-diff line to its CSS class for coloring.
func diffLineClass(line string) string {
	switch {
	case strings.HasPrefix(line, "diff --git"):
		return "diff-file"
	case strings.HasPrefix(line, "index "),
		strings.HasPrefix(line, "similarity "),
		strings.HasPrefix(line, "rename "),
		strings.HasPrefix(line, "copy "),
		strings.HasPrefix(line, "old mode"),
		strings.HasPrefix(line, "new mode"),
		strings.HasPrefix(line, "deleted file"),
		strings.HasPrefix(line, "new file"):
		return "diff-meta"
	case strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "):
		return "diff-path"
	case strings.HasPrefix(line, "@@"):
		return "diff-hunk"
	case strings.HasPrefix(line, "+"):
		return "diff-add"
	case strings.HasPrefix(line, "-"):
		return "diff-del"
	case strings.HasPrefix(line, "\\"):
		return "diff-meta"
	default:
		return "diff-ctx"
	}
}

// highlightXMLLine scans a raw line for XML markup (comments, processing
// instructions, element tags) and emits HTML-escaped output with the markup
// tokens wrapped in syntax-highlight spans. Text outside any markup is
// HTML-escaped verbatim. A line with no "<" is escaped as-is.
func highlightXMLLine(line string) string {
	if !strings.Contains(line, "<") {
		return html.EscapeString(line)
	}
	var b strings.Builder
	b.Grow(len(line))
	i := 0
	for i < len(line) {
		idx := strings.IndexByte(line[i:], '<')
		if idx < 0 {
			b.WriteString(html.EscapeString(line[i:]))
			break
		}
		b.WriteString(html.EscapeString(line[i : i+idx]))
		i += idx
		rest := line[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			end := strings.Index(rest, "-->")
			if end < 0 {
				b.WriteString("<span class=\"xml-comment\">")
				b.WriteString(html.EscapeString(rest))
				b.WriteString("</span>")
				i = len(line)
			} else {
				end += len("-->")
				b.WriteString("<span class=\"xml-comment\">")
				b.WriteString(html.EscapeString(rest[:end]))
				b.WriteString("</span>")
				i += end
			}
		case strings.HasPrefix(rest, "<?"):
			end := strings.Index(rest, "?>")
			if end < 0 {
				b.WriteString("<span class=\"xml-decl\">")
				b.WriteString(html.EscapeString(rest))
				b.WriteString("</span>")
				i = len(line)
			} else {
				end += len("?>")
				b.WriteString("<span class=\"xml-decl\">")
				b.WriteString(html.EscapeString(rest[:end]))
				b.WriteString("</span>")
				i += end
			}
		default:
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				// no closing > on this line; emit escaped remainder.
				b.WriteString(html.EscapeString(rest))
				i = len(line)
			} else {
				end += len(">")
				b.WriteString(highlightXMLTagRaw(rest[:end]))
				i += end
			}
		}
	}
	return b.String()
}

// highlightXMLTagRaw renders a single raw element tag (from "<" to ">") with
// the tag name and attribute name/value pairs individually colored. Every
// piece is HTML-escaped so the output is safe to embed.
func highlightXMLTagRaw(tag string) string {
	if !strings.HasPrefix(tag, "<") || !strings.HasSuffix(tag, ">") {
		return html.EscapeString(tag)
	}
	body := tag[1 : len(tag)-1]
	selfClose := strings.HasSuffix(body, "/")
	if selfClose {
		body = body[:len(body)-1]
	}
	closing := strings.HasPrefix(body, "/")
	if closing {
		body = body[1:]
	}
	var b strings.Builder
	b.WriteString("<span class=\"xml-tag\">")
	b.WriteString(html.EscapeString("<"))
	if closing {
		b.WriteString("/")
	}
	sp := strings.IndexAny(body, " \t")
	if sp < 0 {
		b.WriteString("<span class=\"xml-name\">")
		b.WriteString(html.EscapeString(body))
		b.WriteString("</span>")
	} else {
		name := body[:sp]
		attrs := strings.TrimSpace(body[sp:])
		b.WriteString("<span class=\"xml-name\">")
		b.WriteString(html.EscapeString(name))
		b.WriteString("</span>")
		b.WriteString(highlightXMLAttrsRaw(attrs))
	}
	if selfClose {
		b.WriteString("/")
	}
	b.WriteString(html.EscapeString(">"))
	b.WriteString("</span>")
	return b.String()
}

// _auditAttrRe splits an attribute string into name="value" pairs. It is
// applied to the raw (un-escaped) attribute body.
var _auditAttrRe = regexp.MustCompile(`([\w:.\-]+)\s*=\s*("[^"]*")`)

// highlightXMLAttrsRaw colorises the attribute list of a tag: attribute names
// in one color, double-quoted values in another. Text outside an attribute
// pair (whitespace, stray tokens) is HTML-escaped and emitted verbatim.
func highlightXMLAttrsRaw(attrs string) string {
	if attrs == "" {
		return ""
	}
	var b strings.Builder
	last := 0
	for _, m := range _auditAttrRe.FindAllStringSubmatchIndex(attrs, -1) {
		b.WriteString(html.EscapeString(attrs[last:m[0]]))
		b.WriteString("<span class=\"xml-attr-name\">")
		b.WriteString(html.EscapeString(attrs[m[2]:m[3]]))
		b.WriteString("</span>=")
		b.WriteString("<span class=\"xml-attr-val\">")
		b.WriteString(html.EscapeString(attrs[m[4]:m[5]]))
		b.WriteString("</span>")
		last = m[1]
	}
	b.WriteString(html.EscapeString(attrs[last:]))
	return b.String()
}

// highlightXMLTokens is a backward-compat wrapper that HTML-escapes its input
// before delegating to highlightXMLLine. Callers that already hold raw text
// should call highlightXMLLine directly.
func highlightXMLTokens(raw string) string {
	return highlightXMLLine(raw)
}
