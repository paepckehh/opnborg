package opnborg

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/pmezard/go-difflib/difflib"
)

const (
	// _ollamaTimeout caps how long a single diff summarisation call may wait
	// for the Ollama daemon to answer before that attempt is abandoned and
	// retried. A local Ollama daemon running a large model on consumer GPU
	// or CPU can take several minutes to produce a response; the 240 s
	// (4 minute) ceiling gives the model a patient window to answer while
	// still bounding a wedged server, and pairs with _ollamaMaxRetries so
	// a single wedged call never blocks the loop for the full retry budget.
	_ollamaTimeout = 240 * time.Second
	// _ollamaMaxResponseBytes caps how many bytes of a model-server
	// response body are read. The endpoints here are operator-configured,
	// but a wedged or hostile endpoint could trickle an arbitrarily large
	// body for the full timeout window (per retry attempt) and exhaust the
	// daemon's memory. Legitimate responses (a commit message, a model
	// list) are a few kilobytes, so the cap is never reached in practice;
	// an oversized body simply fails the JSON decode and falls back to the
	// default commit message.
	_ollamaMaxResponseBytes = 4 << 20 // 4 MiB
	// _ollamaMaxRetries bounds how many times opnborg retries a single diff
	// summarisation call when the Ollama daemon times out, returns an error
	// HTTP status, or delivers an empty response. Each attempt is announced
	// on the CLI via displayChan so an operator can see the model server
	// struggling. After the final failed attempt opnborg falls back to the
	// default commit message so the backup is never left uncommitted.
	_ollamaMaxRetries = 5
	// _ollamaRetryBackoff is the delay between consecutive retry attempts.
	// It gives a transiently overloaded model server a brief breathing
	// window before the next call, increasing the chance of success on
	// the subsequent attempt without stalling the backup cadence.
	_ollamaRetryBackoff = 2 * time.Second
	// _ollamaMaxDiffBytes caps the enriched diff payload sent to the model so a
	// multi-megabyte full-config XML rotation does not overrun the model context
	// window. The cap is generous because the enriched diff carries per-file
	// metadata, change stats, and detected OPNsense XML section names alongside
	// the unified hunks, giving the model structured context to ground its
	// commit message in. When a diff exceeds the cap the tail is dropped and a
	// truncation marker is appended so the model knows the input was clipped.
	_ollamaMaxDiffBytes = 256 * 1024
	// _ollamaDiffContext is the number of unchanged context lines emitted around
	// each unified-diff hunk. A wider context window than the default 3 lines
	// lets the model see surrounding OPNsense XML structure (parent elements,
	// sibling rules, aliases, interface names) so it can describe not just what
	// changed but where in the configuration tree the change lives.
	_ollamaDiffContext = 8
	// _ollamaMaxDiffLines caps the number of diff lines sent to the model so a
	// large configuration rotation does not overrun the model context window.
	// Only the first 100 lines of the enriched diff are forwarded; the tail is
	// dropped and a truncation marker is appended so the model knows the input
	// was clipped. This line-based cap works alongside the byte-based
	// _ollamaMaxDiffBytes cap applied earlier in gitDiffText.
	_ollamaMaxDiffLines = 100
	// _ollamaSmallFileBytes is the threshold below which the full new file
	// content is appended to its diff block (in addition to the unified hunks).
	// For small config fragments this lets the model reason about the complete
	// resulting state rather than just the patch, yielding richer descriptions.
	_ollamaSmallFileBytes = 16 * 1024
	// _ollamaGeneratePath is the REST endpoint appended to OLLAMA_DESC_URL.
	_ollamaGeneratePath = "/api/generate"
	// _ollamaTagsPath is the REST endpoint that lists the models currently
	// available on the Ollama daemon. The config dashboard probes it to report
	// server reachability, REST API readiness, and whether the configured
	// model is loaded. /api/tags is the canonical lightweight GET: it does not
	// load or run a model, so it is safe to call on every dashboard render.
	_ollamaTagsPath = "/api/tags"
	// _ollamaHealthTimeout caps a dashboard health probe so a wedged or
	// unreachable Ollama daemon never stalls the page render. The probe is run
	// synchronously on each config dashboard GET.
	_ollamaHealthTimeout = 3 * time.Second
	// _openaiChatCompletionsPath is the REST endpoint appended to
	// OPENAPI_DESC_URL. The OpenAI-compatible chat completions API accepts a
	// JSON body with a messages array and returns a choices array carrying the
	// generated text. It is the OpenAI-compatible equivalent of the Ollama
	// /api/generate endpoint.
	_openaiChatCompletionsPath = "/chat/completions"
	// _openaiModelsPath is the REST endpoint appended to OPENAPI_DESC_URL that
	// lists the models available on the OpenAI-compatible server. The config
	// dashboard probes it to report server reachability and REST API
	// readiness. It is the OpenAI-compatible equivalent of the Ollama
	// /api/tags endpoint.
	_openaiModelsPath = "/models"
	// _openaiDefaultModel is the model name used when OPENAPI_DESC_MODEL is
	// unset. It is a widely available default on OpenAI-compatible servers;
	// operators who need a different model set OPENAPI_DESC_MODEL explicitly.
	_openaiDefaultModel = "gpt-4o-mini"
	// _openaiSystemRole is the role value for the system message in the
	// OpenAI chat completions messages array.
	_openaiSystemRole = "system"
	// _openaiUserRole is the role value for the user message carrying the
	// diff payload in the OpenAI chat completions messages array.
	_openaiUserRole = "user"
	// _openaiAssistantRole is the role value for the assistant message in
	// the OpenAI chat completions messages array.
	_openaiAssistantRole = "assistant"
	// _unifiBackupExt is the file extension of Unifi autoBackup archives.
	// Commits whose changed files are all .unf are committed with the default
	// message without consulting the model: the binary Unifi backup format is
	// not human-readable, so an LLM summary adds no value.
	_unifiBackupExt = ".unf"
	// _unifiAutobackupSubject is the commit subject used when a changeset
	// touches any file under the Unifi autoBackup store (a path containing
	// the "unifi-autobackup" segment). Such changes are synced from the
	// Unifi controller's autoBackup folder as opaque archives opnborg cannot
	// meaningfully describe, so commit-message generation is skipped and the
	// subject is set to this constant verbatim.
	_unifiAutobackupSubject = "unifi-autobackup"
	// _unifiAutobackupTag is the security-impact tag line appended to every
	// unifi-autobackup commit message. It classifies the change as "low"
	// severity (a routine backup rotation with no security impact) and
	// carries the "backup" flag so the BorgAUDIT page can distinguish
	// appliance config commits from plain Unifi backup rotations.
	_unifiAutobackupTag = "tag: low, backup"
)

// _ollamaSystemPrompt is the persona and output contract sent to the model. It
// instructs the model to act as an infrastructure / Unix firewall expert and
// return a short, concise commit message: a single short headline line, a
// blank line, a one-or-two-line summary of what changed and why, and a
// trailing "tag:" line carrying an automated security-impact classification
// (low / medium / high / critical, plus an optional "needs-review" flag) so
// commits can be triaged by risk. The model is told to be brief and factual:
// no deep analysis, no long structured sections, just a quick summary a
// senior reviewer needs to triage the change at a glance. The diff payload
// is enriched with a commit-level summary, per-file metadata (change kind,
// byte/line sizes, +/- counts, detected OPNsense XML top-level sections),
// widened context, and for small files the full resulting content; the prompt
// tells the model how to read that structure so it can ground its summary in
// concrete change geometry rather than only the raw hunks. The prompt also
// carries the server name(s) the changeset applies to (extracted from the
// first path segment of each changed file) as explicit input, so the model
// can anchor its summary to the affected appliance rather than having to
// infer it from the diff paths.
const _ollamaSystemPrompt = `You are a senior infrastructure and Unix firewall engineer with deep expertise in OPNsense and Unifi network appliances. You are reviewing an automated git commit produced by opnborg, a daemon that backs up OPNsense firewall configuration as XML and Unifi controller backups as .unf files.

Your task: read the enriched diff below and author the git commit message for it. Keep it SHORT and concise. Do NOT write a deep, detailed analysis. A quick summary is all that is needed.

The backup store layout puts each appliance's files under a top-level folder named after the server (e.g. "fw01.lan/current.xml" belongs to server fw01.lan). The "Affected server(s):" line below lists the server name(s) derived from the first path segment of every changed file. Use it as explicit input.

The diff is structured. Use it to ground your summary:
- "=== COMMIT SUMMARY ===": changed files with change kind (added/modified/deleted/renamed/copied), per-file +insertions/-deletions, commit-wide totals.
- "=== FILE: <path> ===": a "change:" line, byte/line sizes before/after, per-file insertions/deletions, and when present an "opnsense-xml-sections:" line naming the OPNsense <opnsense> top-level child elements touched (e.g. filter, aliases, interfaces, gateways, nat, ipsec, vpn, cert, users, group, service, package).
- "--- unified diff ---": the actual hunks with widened context.
- "--- full new content ---": when present, the complete resulting file (small files only).

Output contract (obey exactly, no preamble, no markdown fences):
- Line 1: a short, concise commit headline (imperative mood, <= 72 characters, no trailing period).
- Line 2: empty.
- Lines 3+: a BRIEF summary. One to three lines maximum. State what changed and the key security implication in plain language. No structured sections, no bullet lists, no deep analysis. Just a quick, factual summary.
- Final line: a single "tag:" line that classifies the security impact of the change so commits can be triaged by risk. Format it exactly as:

  tag: <severity>[, needs-review]

  Write the tag line as plain text only. Do NOT wrap it or any part of it in markdown formatting. The line must begin with the literal characters "tag:" so an automated grep can find it. Do not add a code fence, a bullet, or any punctuation around it.

  where <severity> is one of: low, medium, high, critical.
  - low: routine or no security impact.
  - medium: changes hardening or exposure in a bounded way.
  - high: broadens attack surface or weakens hardening.
  - critical: removes a key control or broadly exposes a sensitive service.
  Append ", needs-review" when a human should inspect the change before it ships (high/critical severity, ambiguous intent, any auth/cert/IPsec/firewall-defaults change).

If the diff is empty or unintelligible, return exactly: opnborg auto update`

// ollamaGenerateRequest is the JSON body POSTed to the Ollama /api/generate
// REST endpoint with stream=false so the whole response arrives in one shot.
type ollamaGenerateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

// ollamaGenerateResponse is the JSON body returned by Ollama /api/generate
// when stream=false. Only the Response field carries the generated text.
type ollamaGenerateResponse struct {
	Response string `json:"response"`
}

// openaiChatMessage is a single message in the OpenAI chat completions
// messages array. The system message carries the persona prompt and the
// user message carries the diff payload.
type openaiChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// openaiChatRequest is the JSON body POSTed to the OpenAI-compatible
// /chat/completions REST endpoint. Stream is false so the whole response
// arrives in one shot, mirroring the Ollama single-call contract.
type openaiChatRequest struct {
	Model    string              `json:"model"`
	Messages []openaiChatMessage `json:"messages"`
	Stream   bool                `json:"stream"`
}

// openaiChatChoice is a single completion choice in the OpenAI chat
// completions response. The message content carries the generated text.
type openaiChatChoice struct {
	Message openaiChatMessage `json:"message"`
}

// openaiChatResponse is the JSON body returned by the OpenAI-compatible
// /chat/completions endpoint when stream=false. The first choice's message
// content carries the generated text.
type openaiChatResponse struct {
	Choices []openaiChatChoice `json:"choices"`
}

// truncateLines cuts s to at most max lines, appending a truncation marker so
// the model knows the input was clipped. If s has max lines or fewer it is
// returned unchanged.
func truncateLines(s string, max int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= max {
		return s
	}
	return strings.Join(lines[:max], "\n") + "\n--- DIFF TRUNCATED (first " + strconv.Itoa(max) + " lines) ---\n"
}

// ollamaPrompt assembles the full prompt sent to the model: the system persona,
// the affected server name(s) derived from the first path segment of each
// changed file, and the unified diff payload. The server list is injected as
// explicit input so the model can anchor its description to the affected
// appliance(s) rather than having to infer them from the diff paths. The diff
// is truncated to the first _ollamaMaxDiffLines lines before being embedded so
// a large configuration rotation does not overrun the model context window.
func ollamaPrompt(servers []string, diff string) string {
	serverLine := "(none)"
	if len(servers) > 0 {
		serverLine = strings.Join(servers, ", ")
	}
	diff = truncateLines(diff, _ollamaMaxDiffLines)
	return _ollamaSystemPrompt + "\n\nAffected server(s): " + serverLine + "\n\n--- BEGIN DIFF ---\n" + diff + "\n--- END DIFF ---\n"
}

// extractServersFromStatus returns the deduplicated, sorted list of server
// names derived from the first path segment of every changed file in the
// worktree status. The opnborg backup store lays out each appliance's files
// under a top-level folder named after the server (e.g.
// "fw01.lan/current.xml" -> "fw01.lan"), so the first segment is the
// authoritative server identifier. Root-level files with no slash (rare; e.g.
// a stray ".gitignore") contribute no server and are skipped. An empty or nil
// status yields an empty (non-nil) slice.
func extractServersFromStatus(status git.Status) []string {
	seen := make(map[string]struct{})
	for pth := range status {
		idx := strings.IndexByte(pth, '/')
		if idx <= 0 {
			continue
		}
		seen[pth[:idx]] = struct{}{}
	}
	out := slices.Sorted(maps.Keys(seen))
	if out == nil {
		// preserve the historical non-nil empty slice for empty inputs
		out = []string{}
	}
	return out
}

// ollamaGenerate POSTs the prompt to the configured Ollama model and returns
// the generated text. It is the single network call site for the feature.
// Progress is logged at each step (sending, waiting, response received) via
// displayChan so an operator can follow the flow in the daemon log.
func ollamaGenerate(config *OPNCall, prompt string) (string, error) {
	endpoint := strings.TrimRight(config.Ollama.URL, "/") + _ollamaGeneratePath
	displayChan <- fmt.Appendf(nil, "[OLLAMA][SEND] POST %s model=%s prompt=%d bytes", endpoint, config.Ollama.Model, len(prompt))
	body, err := json.Marshal(ollamaGenerateRequest{
		Model:  config.Ollama.Model,
		Prompt: prompt,
		Stream: false,
	})
	if err != nil {
		return "", fmt.Errorf("ollama marshal: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), _ollamaTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", _app+"/"+SemVer)
	displayChan <- fmt.Appendf(nil, "[OLLAMA][WAIT] waiting up to %s for model response", _ollamaTimeout)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama call %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		displayChan <- fmt.Appendf(nil, "[OLLAMA][ERROR] HTTP %s", resp.Status)
		return "", fmt.Errorf("ollama %s: HTTP %s", endpoint, resp.Status)
	}
	displayChan <- fmt.Appendf(nil, "[OLLAMA][RECV] HTTP %s, reading body", resp.Status)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, _ollamaMaxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("ollama read: %w", err)
	}
	var out ollamaGenerateResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("ollama decode: %w", err)
	}
	displayChan <- fmt.Appendf(nil, "[OLLAMA][DONE] response %d bytes", len(out.Response))
	return out.Response, nil
}

// ollamaGenerateWithRetry calls ollamaGenerate up to _ollamaMaxRetries times,
// returning the first non-empty trimmed response. Each failed attempt
// (network/timeout error, non-200 status, JSON decode failure, or an empty
// model response) is announced on the CLI via displayChan so an operator can
// see the model server struggling, and the loop pauses for
// _ollamaRetryBackoff before the next attempt to give a transiently
// overloaded model server breathing room. The returned string is already
// trimmed of surrounding whitespace. When every attempt fails the last
// error is returned so the caller can fall back to the default commit
// message.
func ollamaGenerateWithRetry(config *OPNCall, prompt string) (string, error) {
	return generateWithRetry("OLLAMA", func(attempt int) (string, error) {
		return ollamaGenerate(config, prompt)
	})
}

// openaiGenerate POSTs the prompt to the configured OpenAI-compatible model
// and returns the generated text. It is the single network call site for the
// OpenAI-compatible fallback. The prompt is wrapped in a two-message chat
// (system persona + user diff payload) and sent to the /chat/completions
// endpoint with stream=false so the whole response arrives in one shot. When
// a bearer token is configured it is sent as the Authorization header.
// Progress is logged at each step (sending, waiting, response received) via
// displayChan so an operator can follow the flow in the daemon log.
func openaiGenerate(config *OPNCall, prompt string) (string, error) {
	endpoint := strings.TrimRight(config.OpenAI.URL, "/") + _openaiChatCompletionsPath
	displayChan <- fmt.Appendf(nil, "[OPENAI][SEND] POST %s model=%s prompt=%d bytes", endpoint, config.OpenAI.Model, len(prompt))
	body, err := json.Marshal(openaiChatRequest{
		Model: config.OpenAI.Model,
		Messages: []openaiChatMessage{
			{Role: _openaiSystemRole, Content: _ollamaSystemPrompt},
			{Role: _openaiUserRole, Content: prompt},
		},
		Stream: false,
	})
	if err != nil {
		return "", fmt.Errorf("openai marshal: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), _ollamaTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("openai request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", _app+"/"+SemVer)
	if config.OpenAI.Token != "" {
		req.Header.Set("Authorization", "Bearer "+config.OpenAI.Token)
	}
	displayChan <- fmt.Appendf(nil, "[OPENAI][WAIT] waiting up to %s for model response", _ollamaTimeout)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("openai call %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		displayChan <- fmt.Appendf(nil, "[OPENAI][ERROR] HTTP %s", resp.Status)
		return "", fmt.Errorf("openai %s: HTTP %s", endpoint, resp.Status)
	}
	displayChan <- fmt.Appendf(nil, "[OPENAI][RECV] HTTP %s, reading body", resp.Status)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, _ollamaMaxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("openai read: %w", err)
	}
	var out openaiChatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("openai decode: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", errors.New("openai returned no choices")
	}
	text := out.Choices[0].Message.Content
	displayChan <- fmt.Appendf(nil, "[OPENAI][DONE] response %d bytes", len(text))
	return text, nil
}

// openaiGenerateWithRetry calls openaiGenerate up to _ollamaMaxRetries times,
// returning the first non-empty trimmed response. It mirrors the Ollama retry
// loop: each failed attempt is announced on the CLI via displayChan, the loop
// pauses for _ollamaRetryBackoff between attempts, and the returned string is
// already trimmed. When every attempt fails the last error is returned so the
// caller can fall back to the default commit message.
func openaiGenerateWithRetry(config *OPNCall, prompt string) (string, error) {
	return generateWithRetry("OPENAI", func(attempt int) (string, error) {
		return openaiGenerate(config, prompt)
	})
}

// generateWithRetry is the shared retry loop used by both the Ollama and
// OpenAI-compatible backends. tag is the log prefix ("OLLAMA" or "OPENAI")
// used in the displayChan progress lines. call is the single-attempt
// generation function; its attempt argument is 1-indexed for log messages.
// The loop returns the first non-empty trimmed response, or the last error
// when every attempt fails.
func generateWithRetry(tag string, call func(attempt int) (string, error)) (string, error) {
	var lastErr error
	for attempt := 1; attempt <= _ollamaMaxRetries; attempt++ {
		if attempt > 1 {
			displayChan <- fmt.Appendf(nil, "[%s][RETRY %d/%d] backing off %s then retrying", tag, attempt, _ollamaMaxRetries, _ollamaRetryBackoff)
			time.Sleep(_ollamaRetryBackoff)
		}
		displayChan <- fmt.Appendf(nil, "[%s][ATTEMPT %d/%d] calling model", tag, attempt, _ollamaMaxRetries)
		msg, err := call(attempt)
		if err == nil {
			msg = strings.TrimSpace(msg)
			if msg != "" {
				displayChan <- fmt.Appendf(nil, "[%s][OK] model responded on attempt %d/%d", tag, attempt, _ollamaMaxRetries)
				return msg, nil
			}
			lastErr = errors.New(tag + " returned an empty response")
			displayChan <- fmt.Appendf(nil, "[%s][RETRY %d/%d] empty response from model", tag, attempt, _ollamaMaxRetries)
		} else {
			lastErr = err
			displayChan <- fmt.Appendf(nil, "[%s][RETRY %d/%d] %s", tag, attempt, _ollamaMaxRetries, err.Error())
		}
	}
	displayChan <- fmt.Appendf(nil, "[%s][FAIL] all %d attempts exhausted, falling back to default message", tag, _ollamaMaxRetries)
	return "", lastErr
}

type ollamaTagsModel struct {
	Name string `json:"name"`
}

// ollamaTagsResponse is the JSON body returned by Ollama /api/tags. It lists
// the models currently materialised on the daemon (i.e. already pulled), which
// is what the config dashboard uses to decide whether the configured model is
// "ready" without having to run a generation.
type ollamaTagsResponse struct {
	Models []ollamaTagsModel `json:"models"`
}

// ollamaHealth is the result of a config-dashboard probe against the Ollama
// daemon. The three booleans are layered: ServerReachable means a TCP/HTTP
// connection succeeded; APIReady means the daemon answered /api/tags with a
// parseable JSON body (so the REST API is up); ModelReady means the configured
// model is present in that list (i.e. already pulled and available to run).
// Err carries the first failure reason, if any, for display.
type ollamaHealth struct {
	ServerReachable bool
	APIReady        bool
	ModelReady      bool
	Err             string
}

// ollamaHealthCheck probes the configured Ollama daemon and reports server
// reachability, REST API readiness, and whether the configured model is loaded.
// It is called from the config dashboard on every render, so it uses a short
// timeout (_ollamaHealthTimeout) and never blocks the page on a wedged daemon.
// When Ollama is not enabled the returned health is all-false with no probe.
func ollamaHealthCheck(config *OPNCall) ollamaHealth {
	var h ollamaHealth
	if !config.Ollama.Enable {
		return h
	}
	endpoint := strings.TrimRight(config.Ollama.URL, "/") + _ollamaTagsPath
	ctx, cancel := context.WithTimeout(context.Background(), _ollamaHealthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		h.Err = fmt.Sprintf("build request: %v", err)
		return h
	}
	req.Header.Set("User-Agent", _app+"/"+SemVer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.Err = fmt.Sprintf("server unreachable: %v", err)
		return h
	}
	defer resp.Body.Close()
	h.ServerReachable = true
	if resp.StatusCode != http.StatusOK {
		h.Err = fmt.Sprintf("api: HTTP %s", resp.Status)
		return h
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, _ollamaMaxResponseBytes))
	if err != nil {
		h.Err = fmt.Sprintf("read body: %v", err)
		return h
	}
	var tags ollamaTagsResponse
	if err := json.Unmarshal(raw, &tags); err != nil {
		h.Err = fmt.Sprintf("decode /api/tags: %v", err)
		return h
	}
	h.APIReady = true
	model := strings.TrimSpace(config.Ollama.Model)
	for _, m := range tags.Models {
		if ollamaModelMatch(m.Name, model) {
			h.ModelReady = true
			break
		}
	}
	if !h.ModelReady {
		h.Err = fmt.Sprintf("model %q not in /api/tags (have %d models)", model, len(tags.Models))
	}
	return h
}

// ollamaModelMatch reports whether a model name returned by /api/tags
// corresponds to the configured model. Ollama returns fully-qualified names
// such as "llama3:latest" while the configured OLLAMA_DESC_MODEL may be the bare
// "llama3", so an exact match or a "<model>:<tag>" prefix match both count.
func ollamaModelMatch(have, want string) bool {
	if have == "" || want == "" {
		return false
	}
	if have == want {
		return true
	}
	return strings.HasPrefix(have, want+":")
}

// openaiModelsModel is a single model entry in the OpenAI-compatible
// /models response. The id field carries the model name.
type openaiModelsModel struct {
	ID string `json:"id"`
}

// openaiModelsResponse is the JSON body returned by the OpenAI-compatible
// /models endpoint. It lists the models available on the server, which the
// config dashboard uses to report server reachability and REST API readiness.
type openaiModelsResponse struct {
	Data []openaiModelsModel `json:"data"`
}

// openaiHealth is the result of a config-dashboard probe against the
// OpenAI-compatible server. It mirrors ollamaHealth: ServerReachable means a
// TCP/HTTP connection succeeded; APIReady means the server answered /models
// with a parseable JSON body; ModelReady means the configured model is present
// in that list. Err carries the first failure reason, if any, for display.
// The debug fields (Endpoint, HTTPStatus, ModelCount, AvailableModels) give
// the operator actionable detail when a probe fails or the configured model
// is not found.
type openaiHealth struct {
	ServerReachable bool
	APIReady        bool
	ModelReady      bool
	Err             string
	Endpoint        string
	HTTPStatus      string
	ModelCount      int
	AvailableModels []string
}

// openaiHealthCheck probes the configured OpenAI-compatible server and reports
// server reachability, REST API readiness, and whether the configured model is
// available. It is the OpenAI-compatible counterpart of ollamaHealthCheck and
// is called from the config dashboard on every render with a short timeout
// (_ollamaHealthTimeout) so a wedged server never stalls the page. When the
// OpenAI-compatible feature is not enabled the returned health is all-false
// with no probe.
func openaiHealthCheck(config *OPNCall) openaiHealth {
	var h openaiHealth
	if !config.OpenAI.Enable {
		return h
	}
	h.Endpoint = strings.TrimRight(config.OpenAI.URL, "/") + _openaiModelsPath
	ctx, cancel := context.WithTimeout(context.Background(), _ollamaHealthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.Endpoint, nil)
	if err != nil {
		h.Err = fmt.Sprintf("build request: %v", err)
		return h
	}
	req.Header.Set("User-Agent", _app+"/"+SemVer)
	if config.OpenAI.Token != "" {
		req.Header.Set("Authorization", "Bearer "+config.OpenAI.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.Err = fmt.Sprintf("server unreachable: %v", err)
		return h
	}
	defer resp.Body.Close()
	h.ServerReachable = true
	h.HTTPStatus = resp.Status
	if resp.StatusCode != http.StatusOK {
		h.Err = fmt.Sprintf("api: HTTP %s", resp.Status)
		return h
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, _ollamaMaxResponseBytes))
	if err != nil {
		h.Err = fmt.Sprintf("read body: %v", err)
		return h
	}
	var models openaiModelsResponse
	if err := json.Unmarshal(raw, &models); err != nil {
		h.Err = fmt.Sprintf("decode /models: %v", err)
		return h
	}
	h.APIReady = true
	h.ModelCount = len(models.Data)
	model := strings.TrimSpace(config.OpenAI.Model)
	h.ModelReady = slices.ContainsFunc(models.Data, func(m openaiModelsModel) bool { return m.ID == model })
	for _, m := range models.Data {
		h.AvailableModels = append(h.AvailableModels, m.ID)
	}
	if !h.ModelReady {
		h.Err = fmt.Sprintf("model %q not in /models (have %d models)", model, len(models.Data))
	}
	return h
}

// onlyUnifiChanges reports whether every changed file in the worktree status
// is a Unifi .unf backup. Such commits are committed with the default message
// without consulting the model: the .unf format is an opaque binary archive an
// LLM cannot meaningfully summarise. An empty status returns false so a clean
// worktree is never misclassified.
func onlyUnifiChanges(status git.Status) bool {
	if len(status) == 0 {
		return false
	}
	for p := range status {
		if !strings.HasSuffix(p, _unifiBackupExt) {
			return false
		}
	}
	return true
}

// hasUnifiAutobackupChange reports whether any changed file in the worktree
// status lives under the Unifi autoBackup store, i.e. its path contains the
// "unifi-autobackup" segment. opnborg syncs Unifi controller autoBackup
// archives into the store as opaque files it cannot meaningfully describe, so
// when such a file is part of a changeset the Ollama commit-message generation
// is skipped entirely and the commit subject is set to
// _unifiAutobackupSubject verbatim. This catches both pure-Unifi changesets
// and mixed changesets where a Unifi autoBackup rotation lands in the same
// commit as an OPNsense XML backup.
func hasUnifiAutobackupChange(status git.Status) bool {
	for p := range status {
		if strings.Contains(p, _unifiAutobackupSubject) {
			return true
		}
	}
	return false
}

// fileDiffStat summarises a single changed file for the enriched diff. The
// model uses it to ground its commit message in concrete change geometry
// (which file, what kind of change, how big, which OPNsense XML sections are
// touched) instead of only the raw unified hunks.
type fileDiffStat struct {
	path       string
	kind       string
	insertions int
	deletions  int
	oldBytes   int
	newBytes   int
	oldLines   int
	newLines   int
	sections   []string
}

// changeKind maps a go-git FileStatus to a human-readable change label that the
// model can reason about: added, modified, deleted, renamed, copied, or
// untracked. The worktree status is the authoritative signal because the diff
// is computed against HEAD directly.
func changeKind(st *git.FileStatus) string {
	switch {
	case st.Worktree == git.Untracked:
		return "added"
	case st.Worktree == git.Deleted:
		return "deleted"
	case st.Staging == git.Renamed || st.Worktree == git.Renamed:
		return "renamed"
	case st.Staging == git.Copied || st.Worktree == git.Copied:
		return "copied"
	default:
		// every other state (modified in either tree, or mixed) is a change
		// to an existing file: report it as modified
		return "modified"
	}
}

// countHunkAddsDels walks the unified-diff text for a file and counts the lines
// added (lines starting with '+', excluding the '+++' header) and removed
// (lines starting with '-', excluding the '---' header). These numbers feed
// the per-file and commit-level stats blocks so the model sees the change
// magnitude at a glance.
func countHunkAddsDels(diff string) (int, int) {
	var ins, del int
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		// only skip the exact unified-diff file headers, not content lines
		// that genuinely start with +++ or ---
		case line == "+++" || strings.HasPrefix(line, "+++ "):
			continue
		case line == "---" || strings.HasPrefix(line, "--- "):
			continue
		case strings.HasPrefix(line, "+"):
			ins++
		case strings.HasPrefix(line, "-"):
			del++
		}
	}
	return ins, del
}

// xmlTopLevelSections inspects the old and new file content for OPNsense
// <opnsense> configuration XML and returns the names of the direct child
// elements of <opnsense> that appear in either side. This lets the model anchor
// its description to the affected configuration subtrees (filter, aliases,
// interfaces, gateways, nat, ipsec, vpn, cert, users, ...). Non-XML files or
// malformed XML yield an empty slice; the function never errors so a parse
// failure can never block the diff.
func xmlTopLevelSections(old, new string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, content := range []string{old, new} {
		dec := xml.NewDecoder(strings.NewReader(content))
		depth := 0
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			start, ok := tok.(xml.StartElement)
			if !ok {
				if _, isEnd := tok.(xml.EndElement); isEnd {
					depth--
				}
				continue
			}
			depth++
			// The first StartElement is the document root (<opnsense> for a
			// config.xml). Its direct children (depth == 2) are the top-level
			// configuration sections we want to surface.
			if depth == 2 {
				name := start.Name.Local
				if _, hit := seen[name]; !hit {
					seen[name] = struct{}{}
					out = append(out, name)
				}
			}
		}
	}
	return out
}

// renderCommitSummary produces the header block prefixed to the enriched diff.
// It lists every changed file with its change kind and +/- line counts plus the
// commit-wide totals, giving the model a compact overview before it reads the
// per-file hunks.
func renderCommitSummary(stats []fileDiffStat, totalIns, totalDel int) string {
	var b strings.Builder
	b.WriteString("=== COMMIT SUMMARY ===\n")
	fmt.Fprintf(&b, "files changed: %d\n", len(stats))
	fmt.Fprintf(&b, "total insertions: %d\n", totalIns)
	fmt.Fprintf(&b, "total deletions: %d\n", totalDel)
	b.WriteString("files:\n")
	for _, s := range stats {
		fmt.Fprintf(&b, "  - %s (%s, +%d/-%d)\n", s.path, s.kind, s.insertions, s.deletions)
	}
	b.WriteString("=== END SUMMARY ===\n\n")
	return b.String()
}

// renderFileBlock produces the enriched per-file block: a metadata header
// (change kind, byte/line sizes, detected XML sections), the unified hunks with
// widened context, and for small files the full resulting content so the model
// can describe the complete new state rather than only the patch.
func renderFileBlock(stat fileDiffStat, diff, workContent string) string {
	var b strings.Builder
	b.WriteString("=== FILE: ")
	b.WriteString(stat.path)
	b.WriteString(" ===\n")
	b.WriteString("change: ")
	b.WriteString(stat.kind)
	b.WriteString("\n")
	fmt.Fprintf(&b, "size: %d bytes -> %d bytes\n", stat.oldBytes, stat.newBytes)
	fmt.Fprintf(&b, "lines: %d -> %d\n", stat.oldLines, stat.newLines)
	fmt.Fprintf(&b, "insertions: %d, deletions: %d\n", stat.insertions, stat.deletions)
	if len(stat.sections) > 0 {
		fmt.Fprintf(&b, "opnsense-xml-sections: %s\n", strings.Join(stat.sections, ", "))
	}
	b.WriteString("--- unified diff ---\n")
	b.WriteString(diff)
	if stat.kind != "deleted" && len(workContent) > 0 && len(workContent) <= _ollamaSmallFileBytes {
		b.WriteString("--- full new content ---\n")
		b.WriteString(workContent)
		if !strings.HasSuffix(workContent, "\n") {
			b.WriteString("\n")
		}
	}
	b.WriteString("=== END FILE ===\n\n")
	return b.String()
}

// gitDiffText computes an enriched unified diff between the HEAD tree and the
// working tree of the repository. Beyond the raw hunks it emits a commit-level
// summary, per-file metadata (change kind, byte/line sizes, +/- counts,
// detected OPNsense XML top-level sections), widened context lines, and for
// small files the full resulting content. It reads working-tree files via the
// worktree filesystem and HEAD blobs via the object store, so it never needs to
// build an intermediate tree from the index. The result is capped at
// _ollamaMaxDiffBytes; an over-long diff is truncated with a marker so the
// model knows the input was clipped. An empty string is returned when there is
// no HEAD yet (first commit) or no changes to diff.
func gitDiffText(repo *git.Repository, wtree *git.Worktree) (string, error) {
	head, err := repo.Head()
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return "", nil
		}
		return "", err
	}
	headCommit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return "", err
	}
	headTree, err := headCommit.Tree()
	if err != nil {
		return "", err
	}
	status, err := wtree.Status()
	if err != nil {
		return "", err
	}
	if status.IsClean() {
		return "", nil
	}
	// Collect and sort changed paths so the diff is deterministic across runs
	// and across hosts, regardless of map iteration order.
	paths := slices.Sorted(maps.Keys(status))
	var buf bytes.Buffer
	var totalIns, totalDel int
	fs := wtree.Filesystem
	stats := make([]fileDiffStat, 0, len(paths))
	for _, pth := range paths {
		if isApprovalDBPath(pth) || strings.HasPrefix(pth, _approvalDBDir+"/") || pth == _approvalDBDir {
			// the approval ledger never reaches the model prompt, not even
			// as a diff of a legacy tracked copy
			continue
		}
		st := status[pth]
		headContent, err := headFileContent(headTree, pth)
		if err != nil {
			return "", err
		}
		var workContent string
		if st.Worktree != git.Deleted {
			if f, err := fs.Open(pth); err == nil {
				b, rerr := io.ReadAll(f)
				f.Close()
				if rerr != nil {
					return "", rerr
				}
				workContent = string(b)
			} else {
				// Surface the unreadable worktree file instead of silently
				// diffing it as fully deleted: the model would otherwise author
				// a misleading "removed config X" commit message for a file that
				// is actually intact.
				displayChan <- []byte("[OLLAMA][DIFF][SKIP-UNREADABLE] " + pth + " " + err.Error())
			}
		}
		diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A:        difflib.SplitLines(headContent),
			FromFile: "a/" + pth,
			B:        difflib.SplitLines(workContent),
			ToFile:   "b/" + pth,
			Context:  _ollamaDiffContext,
		})
		if err != nil {
			return "", err
		}
		ins, del := countHunkAddsDels(diff)
		stat := fileDiffStat{
			path:       pth,
			kind:       changeKind(st),
			insertions: ins,
			deletions:  del,
			oldBytes:   len(headContent),
			newBytes:   len(workContent),
			oldLines:   len(difflib.SplitLines(headContent)),
			newLines:   len(difflib.SplitLines(workContent)),
			sections:   xmlTopLevelSections(headContent, workContent),
		}
		stats = append(stats, stat)
		totalIns += ins
		totalDel += del
		buf.WriteString(renderFileBlock(stat, diff, workContent))
		if buf.Len() > _ollamaMaxDiffBytes {
			break
		}
	}
	out := buf.String()
	if len(out) > _ollamaMaxDiffBytes {
		out = truncateUTF8(out, _ollamaMaxDiffBytes) + "\n--- DIFF TRUNCATED ---\n"
	}
	if out == "" {
		return "", nil
	}
	return renderCommitSummary(stats, totalIns, totalDel) + out, nil
}

// truncateUTF8 cuts s to at most max bytes without splitting a multi-byte
// UTF-8 rune at the cut point, so the result is always valid UTF-8. The diff
// payload is fed to the model and rendered in the WebUI, both of which expect
// well-formed text even when OPNsense XML comments carry non-ASCII characters.
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	n := max
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// headFileContent returns the textual content of the file at pth in the HEAD
// tree, or an empty string when the file is absent from HEAD (a newly added
// file). A read error is propagated.
func headFileContent(tree *object.Tree, pth string) (string, error) {
	entry, err := tree.FindEntry(pth)
	if err != nil {
		if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrFileNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
			return "", nil
		}
		return "", err
	}
	f, err := tree.TreeEntryFile(entry)
	if err != nil {
		return "", err
	}
	return f.Contents()
}

// generateCommitMessage produces the commit message for an upcoming backup
// commit. When neither Ollama nor OpenAI-compatible generation is enabled (or
// the change set is entirely Unifi .unf files) the default message _commitMsg
// is returned so the commit proceeds without any network round-trip. The
// security-approval ledger (.db directory and every approval.db file or
// SQLite WAL sidecar) is never part of a changeset: it is gitignored and
// gitCommit skips every approval-ledger path at staging time, so it never
// reaches this function.
// When the change set touches any file under the Unifi autoBackup store (a
// path containing "unifi-autobackup") the model generation is skipped and the
// commit subject is set to _unifiAutobackupSubject verbatim, since those
// archives are opaque Unifi controller rotations opnborg cannot meaningfully
// describe. When enabled and the change set is describable, a single REST
// call asks the model for the full commit message: a short headline, a brief
// one-to-three line summary, and a trailing "tag:" severity line. The model's
// response is returned verbatim (trimmed). When Ollama is enabled it is tried
// first; on failure it falls back to the OpenAI-compatible backend when that
// is also configured. When only the OpenAI-compatible backend is enabled it is
// used directly. On any error or empty response from both backends the default
// message is used as a fallback so a model outage never blocks the backup
// from being committed. Progress at each step is logged via displayChan.
func generateCommitMessage(config *OPNCall, repo *git.Repository, wtree *git.Worktree) string {
	if !config.Ollama.Enable && !config.OpenAI.Enable {
		return _commitMsg
	}
	status, err := wtree.Status()
	if err != nil {
		displayChan <- []byte("[OLLAMA][STATUS][FAIL] " + err.Error())
		return _commitMsg
	}
	if hasUnifiAutobackupChange(status) {
		displayChan <- []byte("[OLLAMA][SKIP] unifi-autobackup changeset, using static subject")
		return _unifiAutobackupSubject + "\n\n" + _unifiAutobackupTag + "\n"
	}
	if onlyUnifiChanges(status) {
		displayChan <- []byte("[OLLAMA][SKIP] .unf-only changeset, using default message")
		return _commitMsg
	}
	displayChan <- []byte("[OLLAMA][DIFF] building enriched diff for model")
	diff, err := gitDiffText(repo, wtree)
	if err != nil {
		displayChan <- []byte("[OLLAMA][DIFF][FAIL] " + err.Error())
		return _commitMsg
	}
	if strings.TrimSpace(diff) == "" {
		displayChan <- []byte("[OLLAMA][DIFF] empty diff, using default message")
		return _commitMsg
	}
	servers := extractServersFromStatus(status)
	prompt := ollamaPrompt(servers, diff)
	// Try the Ollama backend first when enabled; on failure fall back to the
	// OpenAI-compatible backend when that is also configured.
	if config.Ollama.Enable {
		displayChan <- fmt.Appendf(nil, "[OLLAMA][PROMPT] servers=%v diff=%d bytes, sending to model", servers, len(diff))
		msg, err := ollamaGenerateWithRetry(config, prompt)
		if err == nil {
			displayChan <- []byte("[OLLAMA][OK] commit message generated")
			return msg
		}
		displayChan <- []byte("[OLLAMA][FAIL] " + err.Error())
		if !config.OpenAI.Enable {
			return _commitMsg
		}
		displayChan <- []byte("[OPENAI][FALLBACK] Ollama failed, falling back to OpenAI-compatible backend")
	}
	// OpenAI-compatible backend (used directly when Ollama is disabled, or as
	// a fallback after Ollama fails).
	displayChan <- fmt.Appendf(nil, "[OPENAI][PROMPT] servers=%v diff=%d bytes, sending to model", servers, len(diff))
	msg, err := openaiGenerateWithRetry(config, prompt)
	if err != nil {
		displayChan <- []byte("[OPENAI][FAIL] " + err.Error())
		return _commitMsg
	}
	displayChan <- []byte("[OPENAI][OK] commit message generated")
	return msg
}

// _authorNameMaxRunes caps the git commit author name derived from an
// Ollama commit headline. Git author names have no hard length limit, but the
// model's headline can run up to its 72-character contract ceiling, which is
// fine for `git log --format=%an`; we still cap to keep the commit log tidy.
const _authorNameMaxRunes = 72

// authorFromCommitMessage returns a short, sanitised version of the
// headline of an Ollama-assisted commit message, suitable for use as the git
// commit author name in place of the static OPNBORG-AUTO-COMMIT handle. An
// Ollama commit is recognised by the trailing "tag:" security-impact line the
// model is prompted to emit (and that opnborg also writes verbatim for
// unifi-autobackup commits); the default message and plain manual commits
// carry no such line and return "" so the caller keeps the static
// _authorName handle. The first non-empty line of the message is taken as the
// headline, has runs of whitespace collapsed, and drops control characters
// and the characters git's identity parser treats specially (<, >, ", \) so
// the result is always a valid git identity, then is truncated to
// _authorNameMaxRunes. An empty input or an input with no headline returns "".
func authorFromCommitMessage(msg string) string {
	firstLine := strings.TrimSpace(msg)
	if firstLine == "" {
		return ""
	}
	if i := strings.IndexByte(firstLine, '\n'); i >= 0 {
		firstLine = strings.TrimSpace(firstLine[:i])
	}
	// Recognise Ollama-authored messages by their trailing "tag:" severity
	// line; a bare manual commit subject or the default message must not be
	// reused as the author name.
	if !hasAuditTagLine(msg) {
		return ""
	}
	if firstLine == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(firstLine))
	lastSpace := false
	n := 0
	for _, r := range firstLine {
		switch {
		case r == ' ' || r == '\t':
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
				n++
			}
			continue
		case r < 0x20 || r == '<' || r == '>' || r == '"' || r == '\\':
			continue
		default:
			b.WriteRune(r)
			lastSpace = false
			n++
		}
		if n >= _authorNameMaxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
