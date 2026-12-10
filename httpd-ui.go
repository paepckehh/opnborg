package opnborg

import _ "embed"

//go:embed resources/borg.png
var _favicon []byte

// see api.go
var _head, _headStatic, _forceRedirect string

// _bodyHead is the header for pages that do not carry a live request
// (kept for test + placeholder rendering paths). It is a var (not a const)
// because it embeds SemVer, which is overridable via -ldflags at build time.
var _bodyHead = "<header class=\"app-header\"><h1>" + _app + "</h1><div class=\"semver\"><a href=\"https://paepcke.de/opnborg\">[ " + SemVer + " ]</a></div></header>" + _lf

const (
	_lf = "\n"

	_htmlStart = "<!doctype html><html>" + _lf
	_htmlEnd   = "</html>"

	_bodyStart = "<body>" + _lf
	_bodyEnd   = "</body>" + _lf

	// _bodyFooter is the static page footer.
	_bodyFooter = "<footer><div class=\"footer-links\"><a href=\"https://paepcke.de/opnborg\">" + _git + "</a><a href=\"https://infosec.exchange/@paepcke\">" + _social + "</a></div><div class=\"footer-sponsor\">SPONSORED-BY: <a href=\"https://pvz.digital\">pvz.digital</a> <a href=\"https://debitor.de\">debitor.de</a></div><div class=\"footer-tag\">RESISTANCE IS FUTILE. YOUR OPNSENSE WILL BE ASSIMILATED.</div></footer>" + _lf

	_forceInfo    = "<div class=\"force-info\"><h2>[ performing backup ]</h2><p>wait for redirect</p></div>"
	_forceButton  = "<a href=\"/force\" class=\"btn btn-force\">[ Backup NOW ]</a>"
	_configButton = "<a href=\"/config\" class=\"btn btn-force\" target=\"_blank\" rel=\"noopener noreferrer\">[ Config Dashboard ]</a>"

	// _forceDashboard is the animated forced-backup progress screen. It
	// replaces the static "wait for redirect" page and streams the live log
	// lines the backup pass emits (polled from /progress) into a terminal
	// console, with a pulsing status, animated progress bar and live stats.
	// The %FG% / %BG% tokens are substituted at Setup() time from the
	// OPN_HTTPD_COLOR_FG / OPN_HTTPD_COLOR_BG theme colors so the dashboard
	// inherits the operator's configured palette.
	_forceDashboard = `<section class="force-dash" id="force-dash">
<div class="fd-orbit"><div class="fd-core"></div></div>
<div class="force-dash-inner">
<div class="fd-status"><span class="fd-tag" id="fd-status-tag" role="status">[ performing backup ]</span><span class="fd-elapsed" id="fd-elapsed">00:00</span></div>
<div class="fd-progress"><div class="fd-progress-bar" id="fd-progress-bar"></div><div class="fd-progress-pct" id="fd-progress-pct">0%</div></div>
<div class="fd-stats">
<div class="fd-stat"><span class="fd-stat-n" id="fd-lines">0</span><span class="fd-stat-l">log lines</span></div>
<div class="fd-stat"><span class="fd-stat-n" id="fd-servers">0</span><span class="fd-stat-l">servers</span></div>
<div class="fd-stat"><span class="fd-stat-n" id="fd-changes">0</span><span class="fd-stat-l">changes</span></div>
<div class="fd-stat"><span class="fd-stat-n" id="fd-errors">0</span><span class="fd-stat-l">errors</span></div>
</div>
<div class="fd-console-wrap">
<div class="fd-console-head">live backup stream</div>
<div class="fd-console" id="fd-console" role="log" aria-live="polite"><div class="fd-line fd-muted" id="fd-placeholder">waiting for backup pass to start...</div></div>
</div>
<div class="fd-hint" id="fd-hint">redirecting back to the hive view when the pass completes</div>
</div>
</section>
<section class="fd-done-box" id="fd-done-overlay" hidden>
<div class="fd-done-title" id="fd-done-title">backup complete</div>
<div class="fd-done-summary" id="fd-done-summary"></div>
<div class="fd-done-hint" id="fd-done-hint">returning to the hive view in <span id="fd-countdown">6</span>s &#8212; click anywhere to extend, or <button type="button" class="btn btn-force fd-stay-btn" id="fd-stay">[ Stay ]</button> to keep this page</div>
</section>
<style>
.force-dash{position:relative;max-width:920px;margin:1.5rem auto;padding:1.25rem;background:var(--card);border:1px solid var(--border);border-radius:12px;box-shadow:0 8px 32px rgba(0,0,0,.35);overflow:hidden}
.force-dash-inner{position:relative;display:flex;flex-direction:column;gap:1rem;z-index:1}
.fd-orbit{position:relative;width:96px;height:96px;margin:0 auto .25rem;display:flex;align-items:center;justify-content:center}
.fd-core{width:16px;height:16px;border-radius:50%;background:var(--accent)}
.fd-done .fd-core{background:var(--ok)}
.fd-status{display:flex;align-items:center;justify-content:space-between;gap:1rem;flex-wrap:wrap}
.fd-tag{font-size:1.1rem;font-weight:600;color:var(--accent);letter-spacing:.08em;text-transform:uppercase}
.fd-done .fd-tag{color:var(--ok)}
.fd-elapsed{color:var(--muted);font-size:1.4rem;font-weight:700;font-variant-numeric:tabular-nums;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
.fd-progress{position:relative;height:10px;background:var(--bg);border:1px solid var(--border);border-radius:99px;overflow:hidden}
.fd-progress-bar{position:absolute;inset:0 100% 0 0;background:var(--accent);border-radius:99px;transition:inset .25s ease-out}
.fd-done .fd-progress-bar{inset:0;background:var(--ok)}
.fd-progress-pct{position:absolute;right:.5rem;top:50%;transform:translateY(-50%);font-size:.6rem;color:var(--muted);font-variant-numeric:tabular-nums;pointer-events:none}
.fd-stats{display:grid;grid-template-columns:repeat(4,1fr);gap:.6rem}
.fd-stat{display:flex;flex-direction:column;align-items:center;padding:.5rem;background:var(--card-2);border:1px solid var(--border);border-radius:8px}
.fd-stat-n{font-size:1.5rem;font-weight:700;color:var(--fg);font-variant-numeric:tabular-nums;line-height:1}
.fd-stat-l{color:var(--muted);font-size:.65rem;text-transform:uppercase;letter-spacing:.08em;margin-top:.2rem}
.fd-bump{color:var(--accent);font-weight:700}
.fd-console-wrap{position:relative;border:1px solid var(--border);border-radius:8px;overflow:hidden;background:#0b0f14}
.fd-console-head{padding:.35rem .7rem;background:#141a22;color:var(--muted);font-size:.7rem;text-transform:uppercase;letter-spacing:.1em;border-bottom:1px solid var(--border);display:flex;align-items:center;gap:.4rem}
.fd-console-head::before{content:"";width:8px;height:8px;border-radius:50%;background:var(--accent)}
.fd-done .fd-console-head::before{background:var(--ok)}
.fd-console{height:300px;overflow-y:auto;padding:.5rem .7rem;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.78rem;line-height:1.45;position:relative}
.fd-line{white-space:pre-wrap;overflow-wrap:anywhere;padding:.1rem 0;border-bottom:1px solid rgba(255,255,255,.02)}
.fd-muted{color:var(--muted);font-style:italic}
.fd-ok{color:var(--ok)}
.fd-err{color:var(--err)}
.fd-warn{color:var(--warn)}
.fd-info{color:var(--accent)}
.fd-line .fd-ts{color:var(--muted);margin-right:.4rem;opacity:.7}
.fd-line .fd-br{color:var(--muted);margin-right:.3rem}
.fd-hint{color:var(--muted);font-size:.78rem;text-align:center}
.fd-done .fd-hint{color:var(--ok)}
.fd-done-box{position:relative;max-width:920px;margin:1.5rem auto;padding:1.5rem 1.25rem;background:var(--card);border:1px solid var(--ok);border-radius:12px;box-shadow:0 8px 32px rgba(0,0,0,.35);display:flex;flex-direction:column;align-items:center;gap:.6rem;text-align:center;overflow:hidden}
.fd-done-box[hidden]{display:none}
.fd-done-summary{color:var(--fg);font-size:.85rem;font-variant-numeric:tabular-nums;line-height:1.6}
.fd-done-summary b{color:var(--accent);font-weight:700}
.fd-done-hint{color:var(--muted);font-size:.8rem}
.fd-done-hint #fd-countdown{color:var(--ok);font-weight:700;font-size:1rem}
.fd-extend-flash{color:var(--accent)}
.fd-stay-btn{padding:.15rem .6rem;font-size:.72rem;margin:0 .2rem}
@media(max-width:640px){.fd-stats{grid-template-columns:repeat(2,1fr)}.fd-console{height:240px}}
@media (prefers-reduced-motion: reduce){.force-dash,.force-dash *,.force-dash *::before,.force-dash *::after,.fd-done-box, .fd-done-box *,.fd-done-box *::before,.fd-done-box *::after{animation:none!important;transition:none!important}}
</style>
<script>
(function(){
  const FORCE=%FORCE%;
  const POLL_MS=800;
  // 25 minutes covers a worst-case pass with model-assisted commit review
  // (up to 5 model retries at 240s timeout each); the timeout is re-armed
  // on every poll that observes a busy pass, so a live pass never times out.
  const MAX_WAIT_MS=1500000;
  const HOLD_MS=6000;
  const CLICK_EXTEND_MS=4000;
  const el={
    root:document.getElementById('force-dash'),
    status:document.getElementById('fd-status-tag'),
    elapsed:document.getElementById('fd-elapsed'),
    bar:document.getElementById('fd-progress-bar'),
    pct:document.getElementById('fd-progress-pct'),
    console:document.getElementById('fd-console'),
    lines:document.getElementById('fd-lines'),
    servers:document.getElementById('fd-servers'),
    changes:document.getElementById('fd-changes'),
    errors:document.getElementById('fd-errors'),
    hint:document.getElementById('fd-hint'),
    overlay:document.getElementById('fd-done-overlay'),
    doneSummary:document.getElementById('fd-done-summary'),
    doneHint:document.getElementById('fd-done-hint'),
    countdown:document.getElementById('fd-countdown')
  };
  let since=0, lineCount=0, srvCount=0, chCount=0, erCount=0, seen=new Set(), sawBusy=false, done=false, redirected=false;
  let holdDeadline=0, countdownTimer=null, lastElapsed='00:00';
  const esc=(s)=>s.replace(/[&<>"]/g,(c)=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));
  function classify(msg){
    if(/ERROR|FAIL|UNABLE/.test(msg))return'fd-err';
    if(/WARN/.test(msg))return'fd-warn';
    if(/OK|SUCCESS|FINISH|SUCCESSFUL|UPTODATE/.test(msg))return'fd-ok';
    if(/BACKUP|START|FETCH|GIT|SYNC|UNIFI|SERVICE/.test(msg))return'fd-info';
    return'';
  }
  function fmtMs(ms){
    const s=Math.max(0,Math.floor(ms/1000));
    return String(Math.floor(s/60)).padStart(2,'0')+':'+String(s%60).padStart(2,'0');
  }
  function bump(node,val){
    if(!node||String(node.textContent)===String(val))return;
    node.textContent=val;
  }
  // addLine renders into a detached fragment so a burst of lines (a full
  // force pass can emit hundreds at once) costs ONE layout pass instead of
  // one append + one forced scroll per line on the client.
  function addLine(l,frag){
    if(seen.has(l.seq))return;
    seen.add(l.seq);
    lineCount++;
    const d=new Date(l.ts);
    const ts=String(d.getHours()).padStart(2,'0')+':'+String(d.getMinutes()).padStart(2,'0')+':'+String(d.getSeconds()).padStart(2,'0');
    const div=document.createElement('div');
    div.className='fd-line '+classify(l.msg);
    div.innerHTML='<span class="fd-ts">'+ts+'</span><span class="fd-br">|</span>'+esc(l.msg);
    frag.appendChild(div);
  }
  function setStats(lines){
    for(const m of lines){
      // servers done: every hive member emits exactly one terminal line per
      // pass (unchanged, stored, fetch failed, store failed). The per-member
      // start line is debug-only, so it cannot be the progress signal.
      if(/\[BACKUP\]\[SERVER\]\[NO-CHANGE\]|\[BACKUP\]\[OK\]\[SUCCESS:XML-STORE-CHECKIN-OF-MODIFIED-XML\]|\[BACKUP\]\[ERROR\]\[FAIL:UNABLE-TO-FETCH-XML\]|\[BACKUP\]\[ERROR\]\[FAIL:XML-STORE-CHECKIN\]/.test(m.msg))srvCount++;
      // changes: an actual store check-in, not every OK/SUCCESS line
      if(/SUCCESS:XML-STORE-CHECKIN-OF-MODIFIED-XML|\[UNIFI\]\[BACKUP\]\[SUCCESSFUL\]/.test(m.msg))chCount++;
      // errors: a real tagged failure, not the word "fail" in a host name
      if(/\[ERROR\]|\[FAIL/.test(m.msg))erCount++;
    }
    bump(el.lines,lineCount);
    bump(el.servers,srvCount);
    bump(el.changes,chCount);
    bump(el.errors,erCount);
  }
  function renderSummary(){
    el.doneSummary.innerHTML=
      '<b>'+lineCount+'</b> log lines &middot; <b>'+srvCount+'</b> servers &middot; <b>'+chCount+'</b> changes &middot; <b>'+erCount+'</b> errors<br>'+
      'elapsed <b>'+lastElapsed+'</b>';
  }
  function finish(title){
    if(done)return;
    done=true;
    el.root.classList.add('fd-done');
    el.status.textContent=title||'[ backup complete ]';
    holdDeadline=Date.now()+HOLD_MS;
    el.pct.textContent='100%';
    el.bar.style.inset='0 0 0 0';
    renderSummary();
    el.overlay.hidden=false;
    countdownTimer=setInterval(updateCountdown,500);
    updateCountdown();
  }
  function stay(){
    holdDeadline=Infinity;
    if(countdownTimer){clearInterval(countdownTimer);countdownTimer=null;}
    el.countdown.textContent='\u221E';
    el.doneHint.classList.add('fd-extend-flash');
  }
  function updateCountdown(){
    const remain=Math.max(0,Math.ceil((holdDeadline-Date.now())/1000));
    el.countdown.textContent=remain;
    if(Date.now()>=holdDeadline){
      clearInterval(countdownTimer);
      redirected=true;
      window.location.href='/';
    }
  }
  const stayBtn=document.getElementById('fd-stay');
  if(stayBtn)stayBtn.addEventListener('click',function(e){e.stopPropagation();stay();});
  window.addEventListener('click',function(e){
    if(!done||holdDeadline===Infinity)return;
    holdDeadline=Math.max(holdDeadline,Date.now())+CLICK_EXTEND_MS;
    el.doneHint.classList.add('fd-extend-flash');
  });
  // Real progress only: servers done / configured targets, both fed by the
  // server snapshot. No fabricated percentage and no client-side tween.
  function updateProgress(targets){
    if(done)return;
    if(!targets){el.pct.textContent='';el.bar.style.inset='0 0 0 0';return;}
    const pct=Math.min(100,Math.round((srvCount/targets)*100));
    el.pct.textContent=pct+'%';
    el.bar.style.inset='0 '+(100-pct)+'% 0 0';
  }
  async function poll(){
    if(redirected||done)return;
    if(document.hidden){setTimeout(poll,POLL_MS*4);return;}
    try{
      const r=await fetch('/progress?since='+since,{cache:'no-store',headers:{'Cache-Control':'no-store'}});
      const d=await r.json();
      const fresh=[];
      const frag=document.createDocumentFragment();
      for(const l of d.lines||[]){if(l.seq>since){since=l.seq;fresh.push(l);}addLine(l,frag);}
      if(frag.childNodes.length){
        const ph=document.getElementById('fd-placeholder');
        if(ph)ph.remove();
        el.console.appendChild(frag);
        el.console.scrollTop=el.console.scrollHeight;
      }
      setStats(fresh);
      updateProgress(d.targets||0);
      // only a live pass advances the timer: the final busy=false poll must
      // not reset the clock to 00:00 in the completion summary
      if(d.busy){
        sawBusy=true;
        lastElapsed=fmtMs(d.elapsed_ms||0);
        el.elapsed.textContent=lastElapsed;
        armTimeout();
      }
      if(sawBusy&&!d.busy){finish();return;}
      if(FORCE>0&&d.armed_for===FORCE&&!d.busy){finish();return;}
    }catch(e){/* transient */}
    setTimeout(poll,POLL_MS);
  }
  let timeoutID=null;
  function onTimeout(){
    if(done)return;
    el.hint.textContent='timeout: redirecting back to the hive view';
    finish('[ backup timed out ]');
  }
  function armTimeout(){if(timeoutID)clearTimeout(timeoutID);timeoutID=setTimeout(onTimeout,MAX_WAIT_MS);}
  // The page ships a <meta http-equiv="refresh"> as a no-JS fallback. With
  // script running it would otherwise still fire at 180 s: mid-pass, and
  // even after the operator pressed [ Stay ]. This script owns navigation
  // from here on, so retire the fallback.
  const meta=document.querySelector('meta[http-equiv="refresh" i]');
  if(meta)meta.remove();
  armTimeout();
  poll();
})();
</script>`

	_git = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path stroke="none" d="M0 0h24v24H0z" fill="none" /><path d="M9 19c-4.3 1.4 -4.3 -2.5 -6 -3m12 5v-3.5c0 -1 .1 -1.4 -.5 -2c2.8 -.3 5.5 -1.4 5.5 -6a4.6 4.6 0 0 0 -1.3 -3.2a4.2 4.2 0 0 0 -.1 -3.2s-1.1 -.3 -3.5 1.3a12.3 12.3 0 0 0 -6.2 0c-2.4 -1.6 -3.5 -1.3 -3.5 -1.3a4.2 4.2 0 0 0 -.1 3.2a4.6 4.6 0 0 0 -1.3 3.2c0 4.6 2.7 5.7 5.5 6c-.6 .6 -.6 1.2 -.5 2v3.5" /></svg><span>Git</span>`

	_social = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path stroke="none" d="M0 0h24v24H0z" fill="none" /><path d="M18.648 15.254c-1.816 1.763 -6.648 1.626 -6.648 1.626a18.262 18.262 0 0 1 -3.288 -.256c1.127 1.985 4.12 2.81 8.982 2.475c-1.945 2.013 -13.598 5.257 -13.668 -7.636l-.026 -1.154c0 -3.036 .023 -4.115 1.352 -5.633c1.671 -1.91 6.648 -1.666 6.648 -1.666s4.977 -.243 6.648 1.667c1.329 1.518 1.352 2.597 1.352 5.633s-.456 4.074 -1.352 4.944z" /><path d="M12 11.204v-2.926c0 -1.258 -.895 -2.278 -2 -2.278s-2 1.02 -2 2.278v4.722m4 -4.722c0 -1.258 .895 -2.278 2 -2.278s2 1.02 2 2.278v4.722" /></svg><span>Mastodon</span>`

	_fail = `<svg xmlns="http://www.w3.org/2000/svg" width="1em" height="1em" viewBox="0 0 24 24"><rect width="10" height="10" x="1" y="1" fill="#a51d2d" rx="1"/><rect width="10" height="10" x="1" y="13" fill="#a51d2d" rx="1"/><rect width="10" height="10" x="13" y="13" fill="#a51d2d" rx="1"/><title>failed: unable to contact</title></svg>`

	_ok = `<?xml version="1.0" encoding="UTF-8" standalone="no"?><svg width="1em" height="1em" viewBox="0 0 252 252" version="1.1" xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" preserveAspectRatio="xMidYMid"><g fill="lime"><path d="M252.722963,5.10923976 C266.230721,18.6106793 228.784285,77.9582562 222.453709,84.2919919 C216.123132,90.6130917 200.043973,84.7974272 186.542533,71.2928287 C173.034776,57.7913892 167.215952,41.7090709 173.546529,35.3784942 C179.873947,29.0447585 239.218365,-8.39851769 252.722963,5.10923976"></path><path d="M63.3047797,19.3941039 C42.6830209,7.69327755 13.3393448,-5.32168052 4.00458729,4.01307703 C-5.4533701,13.4678754 8.0385925,43.4717763 19.8626187,64.1314428 C30.3851491,45.8378452 45.3523509,30.4378645 63.3047797,19.3941039"></path><path d="M232.123317,79.6356695 C234.021858,86.0768102 233.680689,91.3965163 230.600693,94.4701945 C223.407718,101.666329 203.976891,94.0058259 186.4604,77.3359391 C185.237878,76.2397763 184.024834,75.102547 182.833902,73.9084562 C176.500166,67.5715616 171.572172,60.8271597 168.41952,54.6166239 C162.284799,43.610771 160.74954,33.8906191 165.386908,29.2532506 C167.914085,26.7292332 171.957567,26.0405777 176.88872,26.9282483 C180.104551,24.8938714 183.901634,22.6288896 188.065157,20.3070464 C171.136234,11.4777241 151.888628,6.48970982 131.472202,6.48970982 C63.7533535,6.48970982 8.85360686,61.3799796 8.85360686,129.105146 C8.85360686,196.817677 63.7533535,251.714264 131.472202,251.714264 C199.191051,251.714264 254.087638,196.817677 254.087638,129.105146 C254.087638,107.235594 248.347789,86.7275581 238.321217,68.9488727 C236.154163,72.9039036 234.04713,76.5272426 232.123317,79.6356695"></path></g><title>hive member functional</title></svg>`

	_na = `<svg xmlns="http://www.w3.org/2000/svg" width="1em" height="1em" viewBox="0 0 24 24"><circle cx="4" cy="12" r="3" fill="currentColor" opacity=".35"/><circle cx="12" cy="12" r="3" fill="currentColor" opacity=".6"/><circle cx="20" cy="12" r="3" fill="currentColor"/><title>appliance status not yet available, please wait</title></svg>`

	_degraded = `<svg xmlns="http://www.w3.org/2000/svg" width="1em" height="1em" viewBox="0 0 24 24"><rect width="2.8" height="16" x="1" y="4" fill="#1c71d8"/><rect width="2.8" height="10" x="5.8" y="7" fill="#1c71d8"/><rect width="2.8" height="16" x="10.6" y="4" fill="#1c71d8"/><rect width="2.8" height="8" x="15.4" y="8" fill="#1c71d8"/><rect width="2.8" height="12" x="20.2" y="6" fill="#1c71d8"/><title>degraded: partially functional</title></svg>`

	_unifi = `<svg fill="#0559C9" role="img" width="1em" height="1em" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><title>Ubiquiti</title><path d="M23.1627 0h-1.4882v1.4882h1.4882zm-5.2072 10.4226V7.4409l.0007.001h2.9755v2.9762h2.9756v.9433c0 1.0906-.0927 2.3827-.306 3.3973-.1194.5672-.3004 1.1308-.5127 1.672-.2175.5537-.468 1.0841-.7408 1.5595a11.6795 11.6795 0 0 1-1.2456 1.7762l-.0253.0294-.0417.0488c-.1148.1347-.2283.2679-.3531.398a11.7612 11.7612 0 0 1-.4494.4492c-1.9046 1.8343-4.3861 2.98-6.9808 3.243-.3122.032-.939.0652-1.2519.0652-.3139-.001-.9397-.0331-1.252-.0651-2.5946-.263-5.0761-1.4097-6.9806-3.243a11.75 11.75 0 0 1-.4495-.4494c-.131-.1356-.249-.2748-.3683-.4154l-.0006-.0004-.0512-.0603a11.6576 11.6576 0 0 1-1.2456-1.7762c-.2727-.4763-.5233-1.0058-.7408-1.5595-.2123-.5414-.3933-1.1048-.5128-1.6718C.1854 13.743.0927 12.452.0927 11.3616V.1864h5.9518v10.2362s0 .7847.0099 1.0415l.0022.0599v.0004c.0127.332.0247.6575.0594.9812.098.919.3014 1.7913.7203 2.5288.1213.213.2443.42.3915.616.8953 1.1939 2.2577 2.0901 3.9573 2.3398.2022.0294.6108.0552.8149.0552.204 0 .6125-.0258.8149-.0552 1.6996-.2497 3.062-1.146 3.9573-2.3398.148-.196.2701-.403.3914-.616.419-.7375.6224-1.6095.7204-2.5288.0346-.3243.047-.6503.0594-.9831l.0022-.0584c.0099-.2568.0099-1.0415.0099-1.0415zm.7427-8.19h2.2326v2.2319h2.9764v2.9764h-2.9764V4.4654h-2.2326V2.2328Z"/></svg>`
)

// _refreshJS replaces the hive index <meta http-equiv="refresh">: a meta
// refresh reloads even while the operator has the auth dialog open (losing
// everything typed) and while the tab sits in the background. This timer
// reloads only when the page is visible and idle, and re-checks the
// remaining time as soon as the tab regains focus.
const _refreshJS = `<script>
(function(){
  var REFRESH_MS=60000, due=Date.now()+REFRESH_MS;
  function busy(){
    if(document.hidden)return true;
    var a=document.activeElement;
    if(a&&(a.tagName==='INPUT'||a.tagName==='TEXTAREA'||a.tagName==='SELECT'))return true;
    var ids=['auth-dialog','auth-info-dialog','auth-result-dialog'];
    for(var i=0;i<ids.length;i++){var d=document.getElementById(ids[i]);if(d&&!d.hidden)return true;}
    return false;
  }
  setInterval(function(){
    if(Date.now()<due)return;
    if(busy()){due=Date.now()+5000;return;}
    window.location.reload();
  },5000);
  document.addEventListener('visibilitychange',function(){
    if(!document.hidden)due=Math.min(due,Date.now()+1000);
  });
})();
</script>`

// _css is the modern stylesheet injected into the HTML head at Setup() time.
// Theme colors are wired through CSS custom properties so that the
// OPN_HTTPD_COLOR_FG / OPN_HTTPD_COLOR_BG env vars still work.
const _css = `<style>
:root{--fg:%FG%;--bg:%BG%;--card:rgba(28,40,58,.55);--card-2:rgba(38,54,76,.42);--border:rgba(120,160,220,.16);--border-strong:rgba(140,180,255,.34);--accent:#4a9eff;--accent-2:#7cc7ff;--neon:#a06bff;--neon-2:#ff5ec4;--muted:#8a9aaa;--ok:#3fb950;--warn:#d29922;--err:#f85149;--radius:14px;--radius-sm:9px;--shadow:0 8px 32px rgba(0,0,0,.45);--mono:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
/* glass blur filters removed globally: every card re-blurring its
   backdrop while scrolling runs on the Firefox main thread and is
   brutal on low-RAM/low-CPU clients. Flat translucent cards keep the
   visual depth for free. */
*{margin:0;padding:0;box-sizing:border-box}
html{scrollbar-color:var(--accent) transparent;scrollbar-width:thin}
::-webkit-scrollbar{width:9px;height:9px}
::-webkit-scrollbar-thumb{background:linear-gradient(var(--accent),var(--neon));border-radius:99px}
::-webkit-scrollbar-track{background:transparent}
body{font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;background:var(--bg);color:var(--fg);max-width:1400px;margin:0 auto;padding:1rem;line-height:1.5;position:relative;overflow-x:hidden;min-height:100vh}
/* Low-resource theme: static soft tint only — no animated aurora, no
   blur filters, no grid mask layer. Full-screen blurred/animated
   background layers are the heaviest paint a Firefox engine performs
   and burn CPU on every frame on low-power clients. */
body::before{content:"";position:fixed;inset:0;z-index:-2;background:
radial-gradient(42vmin 42vmin at 12% 18%,rgba(74,158,255,.10),transparent 60%),
radial-gradient(48vmin 48vmin at 88% 22%,rgba(160,107,255,.08),transparent 60%),
radial-gradient(52vmin 52vmin at 72% 88%,rgba(255,94,196,.06),transparent 60%);
pointer-events:none}
.app-header{display:flex;align-items:center;justify-content:space-between;padding:1rem 1.1rem;margin-bottom:.5rem;background:var(--card);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow)}
.app-header h1{font-size:1.6rem;letter-spacing:.06em;background:linear-gradient(90deg,var(--accent),var(--neon),var(--neon-2));-webkit-background-clip:text;background-clip:text;color:transparent}
nav{display:flex;flex-wrap:wrap;gap:.5rem;padding:.75rem 0}
nav a{text-decoration:none;flex-shrink:0}
nav a button{background:var(--card-2);color:var(--fg);border:1px solid var(--border);padding:.4rem .85rem;border-radius:99px;cursor:pointer;font-size:.82rem;letter-spacing:.02em}
nav .audit-active button{border-color:var(--accent);background:rgba(74,158,255,.14);color:var(--accent-2)}
.semver{display:inline-flex;align-items:center;font-size:.78rem;margin:0;font-variant-numeric:tabular-nums;font-family:var(--mono);padding:.25rem .7rem;border:1px solid var(--border);border-radius:99px;background:var(--card-2)}
.semver a{color:var(--accent-2);text-decoration:none;letter-spacing:.03em}
.review-banner{display:flex;align-items:center;gap:.6rem;padding:.6rem 1rem;margin-bottom:.6rem;background:rgba(210,153,34,.12);border:1px solid var(--warn);border-radius:var(--radius)}
.review-text{color:var(--warn);font-size:.9rem;font-weight:600;letter-spacing:.02em}
.review-dot{width:10px;height:10px;border-radius:50%;background:var(--warn);flex-shrink:0}
.group{margin:1rem 0;padding:1.1rem;background:var(--card);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow);position:relative;overflow:hidden}
.group-header{display:flex;align-items:baseline;gap:.5rem;flex-wrap:wrap;padding-bottom:.6rem;border-bottom:1px solid var(--border);margin-bottom:.6rem}
.group-header b{font-size:1.12rem;color:var(--accent-2);letter-spacing:.03em}
.group-desc{color:var(--muted);font-size:.85rem}
.group-img{max-width:100%;max-height:64px;object-fit:contain;display:block;border-radius:var(--radius-sm)}
.member-row{display:flex;align-items:stretch;gap:.6rem;flex-wrap:wrap;padding:.55rem 0;border-bottom:1px solid rgba(255,255,255,.05)}
.member-row:last-child{border-bottom:none}
.member-status{display:flex;align-items:center;font-size:1.4rem;flex-shrink:0;min-width:1.6em;justify-content:center}
.member-main{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;flex:1 1 auto;min-width:200px}
.member-links{display:flex;gap:.3rem;flex-wrap:wrap;align-items:center}
.member-links a{flex-shrink:0}
.member-links button{white-space:nowrap}
.member-links a button{background:var(--card-2);color:var(--fg);border:1px solid var(--border);padding:.28rem .55rem;border-radius:6px;cursor:pointer;font-size:.74rem;font-family:var(--mono)}
.member-links a button:hover{border-color:var(--accent);background:rgba(74,158,255,.14)}
.member-links a button img{vertical-align:middle}
.meta-box{display:flex;flex-direction:column;gap:.1rem;padding:.3rem .55rem;border:1px solid var(--border);border-radius:var(--radius-sm);background:var(--card-2);min-width:120px;flex-shrink:0}
.meta-label{color:var(--muted);font-size:.65rem;text-transform:uppercase;letter-spacing:.1em}
.meta-value{color:var(--fg);font-size:.78rem;font-variant-numeric:tabular-nums;word-break:break-word}
.meta-last-seen{border-left:3px solid var(--accent)}
.meta-tag{border-left:3px solid var(--ok)}
.meta-sync{border-left:3px solid var(--ok)}
.meta-skip{border-left:3px solid var(--muted)}
.meta-file{border-left:3px solid var(--accent)}
.meta-err{border-left:3px solid var(--err)}
.backup-section{margin:1rem 0;padding:1rem 1.1rem;background:var(--card);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow);position:relative;overflow:hidden}
.backup-section b{color:var(--accent-2)}
.btn,.btn-force{display:inline-block;margin:.5rem 0;padding:.5rem 1rem;background:rgba(74,158,255,.18);color:var(--fg);border:1px solid var(--border-strong);border-radius:8px;cursor:pointer;text-decoration:none;font-weight:600;letter-spacing:.02em}
.btn-force:hover,.btn:hover{border-color:var(--accent);background:rgba(74,158,255,.28)}
.cfg-intro{color:var(--muted);font-size:.8rem;margin-bottom:.75rem;letter-spacing:.01em}
.force-info{text-align:center;padding:2rem 0}
.force-info h2{color:var(--accent-2)}
footer{margin-top:2rem;padding:1.2rem 1.1rem;border-top:1px solid var(--border);display:flex;flex-direction:column;gap:.35rem;background:var(--card);border:1px solid var(--border);border-radius:var(--radius)}
.footer-links{display:flex;gap:1rem}
.footer-links a{color:var(--accent-2);text-decoration:none;display:flex;align-items:center;gap:.25rem;font-size:.85rem}
.footer-sponsor{color:var(--muted);font-size:.8rem}
.footer-sponsor a{color:var(--accent-2);text-decoration:none}
.footer-sponsor a:hover{color:var(--accent)}
.footer-tag{color:var(--muted);font-size:.72rem;font-style:italic;letter-spacing:.04em}
.dashboard{margin:1.5rem 0;padding:1.1rem;background:var(--card);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow);display:flex;flex-direction:column}
.dashboard > .btn-force{align-self:flex-end;margin:.5rem 0 0 0}
.dashboard h2{font-size:1.12rem;color:var(--accent-2);margin-bottom:.85rem;letter-spacing:.05em}
.dashboard-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:.85rem}
.dash-panel{background:var(--card-2);border:1px solid var(--border);border-radius:var(--radius-sm);padding:.75rem .85rem}
.dash-title{color:var(--accent-2);font-size:.82rem;font-weight:600;text-transform:uppercase;letter-spacing:.1em;margin-bottom:.55rem;padding-bottom:.4rem;border-bottom:1px solid var(--border)}
.dash-row{display:flex;justify-content:space-between;gap:.5rem;padding:.2rem 0;font-size:.78rem}
.dash-label{color:var(--muted);flex-shrink:0;letter-spacing:.02em}
.dash-value{color:var(--fg);text-align:right;word-break:break-word;font-variant-numeric:tabular-nums}
.dash-value:has(.target-chip){display:flex;flex-wrap:wrap;justify-content:flex-end;gap:.2rem .25rem;align-items:center}
.dash-row-below{flex-direction:column;align-items:flex-start;gap:.15rem}
.dash-value-below{text-align:left;display:flex;flex-wrap:wrap;justify-content:flex-start;gap:.2rem .25rem;align-items:center}
.dash-muted{color:var(--muted);font-style:italic}
.dash-ok{color:var(--ok)}
.dash-warn{color:var(--warn)}
.dash-err{color:var(--err)}
.target-chip{display:inline-block;background:var(--card-2);border:1px solid var(--border);border-radius:5px;padding:.05rem .42rem;margin:.1rem .15rem .1rem 0;font-family:var(--mono);font-size:.72rem;white-space:nowrap}
.raw-env-val .target-chip{font-size:.72rem}
@media(max-width:640px){.member-row{flex-direction:column;align-items:flex-start}.member-main{flex-direction:column;align-items:flex-start}.meta-box{width:100%}.dashboard-grid{grid-template-columns:1fr}.raw-env-grid{grid-template-columns:1fr}}
.raw-env-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(320px,1fr));gap:.5rem;margin-top:.6rem}
.raw-env-row{display:flex;gap:.5rem;align-items:baseline;padding:.35rem .5rem;background:var(--card-2);border:1px solid var(--border);border-radius:6px}
.raw-env-name{color:var(--accent-2);font-family:var(--mono);font-size:.75rem;flex:0 0 auto;word-break:break-all}
.raw-env-val{color:var(--fg);font-size:.78rem;word-break:break-word;text-align:right;flex:1 1 auto}
.raw-env-val:has(.target-chip){display:flex;flex-wrap:wrap;justify-content:flex-end;gap:.2rem .25rem;align-items:center}
.raw-env-val code{font-family:var(--mono);font-size:.75rem;background:rgba(0,0,0,.25);padding:.06rem .3rem;border-radius:4px;border:1px solid var(--border)}
.raw-env-sub{color:var(--warn);font-size:.92rem;margin:1.1rem 0 .35rem 0;letter-spacing:.02em}
.raw-env-unknown .raw-env-name{color:var(--err)}
.mode-box{display:inline-flex;align-items:center;font-size:.72rem;font-weight:700;letter-spacing:.08em;text-transform:uppercase;padding:.28rem .75rem;border-radius:99px;font-family:var(--mono);white-space:nowrap;cursor:default}
.mode-monitoring{color:var(--ok);border:1px solid rgba(63,185,80,.55);background:rgba(63,185,80,.12)}
.mode-admin{color:#ffb84d;border:1px solid rgba(248,81,73,.6);background:rgba(248,81,73,.16)}
.mode-lock{color:var(--err);border:1px solid rgba(248,81,73,.6);background:rgba(248,81,73,.14)}
.header-right{display:inline-flex;align-items:center;gap:.55rem}
.auth-nav-btn{background:var(--card-2);color:var(--accent-2);border:1px solid var(--border-strong);padding:.32rem .8rem;border-radius:99px;cursor:pointer;font-size:.76rem;font-weight:600;letter-spacing:.02em;font-family:var(--mono)}
.auth-nav-btn:hover{border-color:var(--accent);background:rgba(74,158,255,.12)}
.auth-nav-btn.auth-locked{color:var(--err);border-color:rgba(248,81,73,.5);cursor:not-allowed;opacity:.85}
.auth-nav-btn.auth-logout{color:var(--warn);border-color:rgba(210,153,34,.5)}
.auth-nav-form{display:inline-flex}
.auth-setup{color:var(--accent-2)}
.btn-dl-locked{display:inline-block;background:var(--card-2);color:var(--muted);border:1px solid var(--border);padding:.28rem .55rem;border-radius:6px;font-size:.74rem;font-family:var(--mono);cursor:pointer;opacity:.45;filter:grayscale(.8)}
.dl-locked{display:inline-flex;cursor:pointer}
.dl-locked:hover{border-color:var(--warn);color:var(--warn);opacity:.8}
.approve-locked{cursor:pointer}
.approve-locked:hover{border-color:var(--warn);color:var(--warn)}
.auth-dialog-backdrop{position:fixed;inset:0;z-index:1000;background:rgba(4,8,14,.72);display:flex;align-items:center;justify-content:center}
.auth-dialog-backdrop[hidden]{display:none}
.auth-dialog{max-width:420px;width:92%;padding:1.4rem 1.5rem;background:var(--card);border:1px solid var(--border-strong);border-radius:var(--radius);box-shadow:0 18px 60px rgba(0,0,0,.6)}
.auth-dialog-title{font-size:1.05rem;font-weight:700;color:var(--accent-2);letter-spacing:.05em;margin-bottom:.3rem}
.auth-dialog-sub{color:var(--muted);font-size:.76rem;margin-bottom:.8rem}
.auth-input{width:100%;padding:.55rem .75rem;margin:.35rem 0;border:1px solid var(--border-strong);border-radius:8px;background:rgba(0,0,0,.35);color:var(--fg);font-size:.9rem;font-family:var(--mono)}
.auth-input:focus{outline:none;border-color:var(--accent)}
.auth-dialog-err{color:var(--err);font-size:.78rem;margin:.4rem 0}
.auth-dialog-fails{color:var(--warn);font-size:.72rem;margin:.3rem 0}
.auth-submit{margin:.5rem .4rem 0 0}
.auth-cancel{background:var(--card-2);color:var(--muted)}
.auth-info-dialog{max-width:460px}
.auth-info-msg{color:var(--warn);font-size:.8rem;margin:.4rem 0;padding:.4rem .55rem;background:rgba(248,81,73,.08);border:1px solid rgba(248,81,73,.25);border-radius:6px}
.auth-info-steps{display:flex;flex-direction:column;gap:.55rem;margin:.6rem 0}
.auth-info-step{display:flex;gap:.6rem;align-items:flex-start;font-size:.82rem;color:var(--fg);line-height:1.4}
.auth-info-num{flex:0 0 auto;min-width:22px;height:22px;border-radius:50%;background:var(--accent);color:var(--bg);font-size:.72rem;font-weight:700;display:flex;align-items:center;justify-content:center}
.auth-info-step code{font-family:var(--mono);font-size:.76rem;background:rgba(0,0,0,.28);padding:.1rem .35rem;border-radius:4px;border:1px solid var(--border);word-break:break-all}
.auth-info-actions{display:flex;gap:.5rem;justify-content:flex-end;margin-top:.5rem}
.auth-info-action{margin-right:.4rem}
.auth-result-dialog{max-width:400px;text-align:center}
.auth-result-icon{font-size:2.6rem;color:var(--warn);margin:.3rem 0 .1rem}
.auth-result-msg{color:var(--err);font-size:.84rem;margin:.4rem 0 .3rem;padding:.45rem .6rem;background:rgba(248,81,73,.08);border:1px solid rgba(248,81,73,.25);border-radius:6px}
.auth-result-note{color:var(--muted);font-size:.76rem;margin:.4rem 0 .6rem;line-height:1.4}
.auth-result-actions{display:flex;justify-content:center;margin-top:.4rem}
.auth-result-ok{min-width:140px;font-size:1rem;padding:.6rem 1.4rem}
.auth-checking{display:flex;flex-direction:column;align-items:center;gap:.55rem;padding:.9rem 0 .2rem 0}.auth-checking[hidden]{display:none}
.auth-checking-text{color:var(--muted);font-size:.76rem;text-align:center}
.auth-clock{position:relative;width:44px;height:44px;border-radius:50%;border:2px solid var(--accent)}
.auth-clock-hand{position:absolute;left:50%;top:50%;width:2px;height:16px;margin-left:-1px;background:var(--accent);transform-origin:top center;animation:auth-rotate 1s linear infinite}
.auth-wait{display:flex;align-items:center;gap:.5rem;color:var(--warn);font-size:.78rem;margin:.4rem 0}.auth-wait[hidden]{display:none}
.auth-wait-clock,.auth-wait-clock-dial{width:9px;height:9px;border-radius:50%;background:var(--err)}
.auth-wait-clock-dial{background:var(--warn);margin-left:-4px}
.auth-env-line{display:flex;gap:.5rem;align-items:baseline;padding:.45rem .55rem;background:var(--card-2);border:1px solid var(--border);border-radius:6px;margin:.35rem 0;flex-wrap:wrap}
.auth-env-code{font-family:var(--mono);font-size:.74rem;background:rgba(0,0,0,.28);padding:.12rem .4rem;border-radius:4px;border:1px solid var(--border);word-break:break-all;flex:1 1 auto;display:block}
.auth-gen-form{display:flex;flex-direction:column;gap:.5rem;max-width:420px;margin:.6rem 0}
.auth-gen-form-pw2{width:100%}
.auth-gen-err{color:var(--err);font-size:.8rem;margin-bottom:.5rem}
.auth-pw-strength{margin:.2rem 0 .1rem 0}
.auth-pw-bar-track{width:100%;height:8px;background:rgba(0,0,0,.4);border:1px solid var(--border);border-radius:99px;overflow:hidden}
.auth-pw-bar-fill{height:100%;width:0;border-radius:99px;transition:width .3s ease-out,background .3s}
.auth-pw-bar-fill.pw-very-weak{background:#f85149;width:10%}
.auth-pw-bar-fill.pw-weak{background:#ff8c42;width:25%}
.auth-pw-bar-fill.pw-fair{background:#d29922;width:50%}
.auth-pw-bar-fill.pw-good{background:#3fb950;width:75%}
.auth-pw-bar-fill.pw-strong{background:#3fb950;width:100%}
.auth-pw-bar-fill.pw-empty{width:0}
.auth-pw-label{font-size:.68rem;color:var(--muted);margin-top:.2rem;letter-spacing:.02em}
.auth-pw-match{font-size:.68rem;margin-top:.1rem;min-height:.85rem}
.auth-pw-match.match-yes{color:var(--ok)}
.auth-pw-match.match-no{color:var(--err)}
.auth-gen-field-label{font-size:.72rem;color:var(--muted);margin-bottom:.15rem;letter-spacing:.02em}
.auth-panel-actions{margin:.55rem 0 .25rem 0}
.auth-gen-warning{background:rgba(248,81,73,.12);border:1px solid rgba(248,81,73,.5);border-radius:6px;padding:.6rem .7rem;margin:.5rem 0;color:var(--warn);font-size:.8rem;line-height:1.4}
.auth-gen-notice{background:rgba(63,185,80,.08);border:1px solid var(--border);border-radius:6px;padding:.5rem .6rem;margin:.5rem 0;font-size:.78rem;color:var(--muted);line-height:1.4}
.auth-pw-field-row{display:flex;gap:.4rem;align-items:center}
.auth-pw-field-row .auth-input{flex:1 1 auto;margin:0}
.auth-pw-toggle{flex:0 0 auto;padding:.4rem .6rem;font-size:.72rem;background:var(--card-2);border:1px solid var(--border-strong);border-radius:8px;color:var(--muted);cursor:pointer;white-space:nowrap}
.auth-pw-toggle:hover{border-color:var(--accent);color:var(--accent)}
.auth-env-box{margin:.5rem 0;padding:.6rem .7rem;background:var(--card-2);border:1px solid var(--border-strong);border-radius:8px}
.auth-env-box-line{display:flex;gap:.5rem;align-items:baseline;padding:.35rem 0}
.auth-env-box-line+.auth-env-box-line{border-top:1px solid var(--border)}
.auth-env-box-code{font-family:var(--mono);font-size:.74rem;background:rgba(0,0,0,.28);padding:.12rem .4rem;border-radius:4px;border:1px solid var(--border);word-break:break-all;flex:1 1 auto;display:block}
.auth-copy-btn{flex:0 0 auto;padding:.4rem .6rem;font-size:.72rem;background:rgba(74,158,255,.16);border:1px solid var(--border-strong);border-radius:6px;color:var(--accent-2);cursor:pointer;white-space:nowrap;display:inline-flex;align-items:center;gap:.3rem}
.auth-copy-btn:hover{border-color:var(--accent)}
.auth-copy-btn.copied{color:var(--ok);border-color:var(--ok)}
@keyframes auth-rotate{from{transform:rotate(0deg)}to{transform:rotate(360deg)}}
.audit-tile{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center}
.backup-tile{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center}
.sync-tile{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center}
.tile-actions{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center;margin-left:auto}
.tile-actions .btn-force{margin:0}
.audit-page{margin:1.5rem 0;padding:1.1rem;background:var(--card);border:1px solid var(--border);border-radius:var(--radius);box-shadow:var(--shadow)}
.audit-page h2{margin-bottom:.6rem}
.audit-list{display:flex;flex-direction:column;gap:.6rem;margin-top:.85rem}
.audit-commit{background:var(--card-2);border:1px solid var(--border);border-radius:var(--radius-sm);overflow:hidden}
.audit-commit[open]{border-color:var(--accent)}
.audit-commit-head{display:flex;flex-wrap:wrap;gap:.6rem;align-items:center;padding:.55rem .8rem;cursor:pointer;list-style:none}
.audit-commit-head::-webkit-details-marker{display:none}
.audit-commit-head:hover{background:rgba(74,158,255,.08)}
.audit-hash{font-family:var(--mono);color:var(--accent-2);font-size:.8rem;font-weight:600}
.audit-author{color:var(--fg);font-size:.8rem;font-weight:600}
.audit-date{color:var(--muted);font-size:.78rem;font-variant-numeric:tabular-nums}
.audit-stats{margin-left:auto;color:var(--muted);font-size:.78rem;font-variant-numeric:tabular-nums}
.audit-message{margin:0;padding:.55rem .8rem;background:rgba(0,0,0,.22);border-top:1px solid var(--border);border-bottom:1px solid var(--border);font-family:var(--mono);font-size:.78rem;line-height:1.5;white-space:pre-wrap;word-break:break-word;color:var(--fg)}
.audit-diff{margin:0;border-bottom:1px solid var(--border)}
.audit-diff>summary.audit-diff-head{cursor:pointer;list-style:none}
.audit-diff>summary.audit-diff-head::-webkit-details-marker{display:none}
.audit-diff[open]>summary.audit-diff-head{color:var(--accent-2);border-bottom:1px solid var(--border)}
.audit-diff-head{padding:.35rem .8rem;background:rgba(0,0,0,.28);color:var(--muted);font-size:.7rem;text-transform:uppercase;letter-spacing:.12em}
.audit-diff-empty{padding:.5rem .8rem}
.audit-diff-locked{cursor:pointer;opacity:.5;filter:grayscale(.7);border:1px solid var(--border);border-radius:var(--radius-sm)}
.audit-diff-locked:hover{border-color:var(--warn);color:var(--warn);opacity:.8}
.audit-diff-locked-msg{padding:.55rem .8rem;font-size:.75rem;color:var(--muted);font-family:var(--mono)}
.audit-diff-body{margin:0;padding:.55rem .8rem;background:#0b0f14;font-family:var(--mono);font-size:.75rem;line-height:1.45;white-space:pre;overflow-x:auto;tab-size:2;border:1px solid var(--border);border-radius:0 0 var(--radius-sm) var(--radius-sm)}
.audit-diff-body code{font-family:inherit;font-size:inherit;background:transparent}
.diff-file{color:#79c0ff;font-weight:600;display:block}
.diff-meta{color:var(--muted)}
.diff-path{color:#79c0ff;font-weight:600}
.diff-hunk{color:#d29922;background:rgba(210,153,34,.08);display:inline-block;width:100%}
.diff-add{color:#3fb950;background:rgba(63,185,80,.07)}
.diff-del{color:#f85149;background:rgba(248,81,73,.07)}
.diff-ctx{color:var(--fg);opacity:.85}
.xml-tag{color:#79c0ff}
.xml-name{color:#d2a8ff;font-weight:600}
.xml-attr-name{color:#d29922}
.xml-attr-val{color:#a5d6ff}
.xml-comment{color:var(--muted);font-style:italic}
.xml-decl{color:#d29922;font-style:italic}
.audit-threat-dash{margin:.6rem 0 1.3rem 0;padding:1.1rem 1.15rem;background:var(--card-2);border:1px solid var(--border);border-radius:var(--radius);overflow:hidden}
.atd-head{display:flex;flex-direction:column;gap:.2rem;margin-bottom:.85rem}
.atd-title{display:flex;align-items:center;gap:.5rem;font-size:1.05rem;font-weight:700;color:var(--fg);letter-spacing:.03em}
.atd-title-emoji{font-size:1.2rem}
.atd-sub{color:var(--muted);font-size:.78rem;letter-spacing:.02em}
.atd-grid{display:grid;grid-template-columns:repeat(5,1fr);gap:.55rem}
.atd-card{display:flex;flex-direction:column;align-items:center;gap:.25rem;padding:.8rem .5rem .7rem .5rem;background:var(--card);border:1px solid var(--border);border-radius:10px;cursor:pointer;text-align:center;font-family:inherit;color:var(--fg);position:relative;overflow:hidden}
.atd-card:hover{border-color:var(--accent)}
.atd-card::after{content:"";position:absolute;left:0;right:0;bottom:0;height:3px;background:var(--sev,transparent)}
.atd-card[data-active="false"]{opacity:.4;filter:grayscale(.6)}
.atd-card-emoji{font-size:1.6rem;line-height:1}
.atd-card-label{font-size:.82rem;font-weight:700;letter-spacing:.04em;text-transform:uppercase}
.atd-card-count{font-size:1.85rem;font-weight:800;font-variant-numeric:tabular-nums;line-height:1}
.atd-card-desc{color:var(--muted);font-size:.62rem;line-height:1.3;min-height:1.6em}
.atd-card-bar{width:100%;height:5px;background:rgba(0,0,0,.3);border-radius:99px;overflow:hidden;margin-top:.25rem}
.atd-card-bar i{display:block;height:100%;border-radius:99px;transition:width .6s ease-out}
.atd-footer{display:flex;flex-wrap:wrap;align-items:center;gap:.75rem .9rem;margin-top:.9rem;padding-top:.7rem;border-top:1px solid var(--border)}
.atd-total{display:flex;align-items:baseline;gap:.3rem}
.atd-total-n{font-size:1.25rem;font-weight:800;color:var(--accent-2);font-variant-numeric:tabular-nums}
.atd-total-l{color:var(--muted);font-size:.72rem;text-transform:uppercase;letter-spacing:.08em}
.atd-review{display:flex;align-items:center;gap:.35rem;color:var(--warn);font-size:.78rem}
.atd-review-emoji{font-size:.95rem}
.atd-review b{color:var(--warn);font-weight:700}
.atd-review i{font-style:normal;color:var(--muted)}
.atd-backup{display:flex;align-items:center;gap:.35rem;color:#58a6ff;font-size:.78rem}
.atd-backup-emoji{font-size:.95rem}
.atd-backup b{color:#58a6ff;font-weight:700}
.atd-backup i{font-style:normal;color:var(--muted)}
.atd-legend{display:flex;flex-wrap:wrap;gap:.3rem;margin-left:auto}
.atd-legend-pill{display:inline-flex;align-items:center;gap:.2rem;padding:.15rem .45rem;border-radius:99px;font-size:.66rem;font-weight:600;border:1px solid;letter-spacing:.02em}
.atd-reset{margin-left:.4rem;background:var(--card);color:var(--muted);border:1px solid var(--border);border-radius:6px;padding:.25rem .55rem;cursor:pointer;font-size:.72rem}
.atd-reset:hover{border-color:var(--accent);color:var(--accent);background:rgba(74,158,255,.12)}
.sev-critical{--sev:#f85149;--sev-bg:rgba(248,81,73,.10);--sev-bd:rgba(248,81,73,.55)}
.sev-high{--sev:#ff8c42;--sev-bg:rgba(255,140,66,.10);--sev-bd:rgba(255,140,66,.55)}
.sev-medium{--sev:#d29922;--sev-bg:rgba(210,153,34,.10);--sev-bd:rgba(210,153,34,.55)}
.sev-low{--sev:#3fb950;--sev-bg:rgba(63,185,80,.10);--sev-bd:rgba(63,185,80,.55)}
.sev-none{--sev:#8a9aaa;--sev-bg:rgba(138,154,170,.08);--sev-bd:rgba(138,154,170,.40)}
.atd-card.sev-critical{border-color:rgba(248,81,73,.35)}
.atd-card.sev-critical::after{background:#f85149}
.atd-card.sev-critical .atd-card-count{color:#f85149}
.atd-card.sev-high{border-color:rgba(255,140,66,.35)}
.atd-card.sev-high::after{background:#ff8c42}
.atd-card.sev-high .atd-card-count{color:#ff8c42}
.atd-card.sev-medium{border-color:rgba(210,153,34,.35)}
.atd-card.sev-medium .atd-card-count{color:#d29922}
.atd-card.sev-low .atd-card-count{color:#3fb950}
.atd-card.sev-none .atd-card-count{color:var(--muted)}
.atd-card .atd-card-bar i{background:var(--sev)}
.atd-legend-pill.sev-critical{color:#f85149;border-color:rgba(248,81,73,.45);background:rgba(248,81,73,.08)}
.atd-legend-pill.sev-high{color:#ff8c42;border-color:rgba(255,140,66,.45);background:rgba(255,140,66,.08)}
.atd-legend-pill.sev-medium{color:#d29922;border-color:rgba(210,153,34,.45);background:rgba(210,153,34,.08)}
.atd-legend-pill.sev-low{color:#3fb950;border-color:rgba(63,185,80,.45);background:rgba(63,185,80,.08)}
.atd-legend-pill.sev-none{color:var(--muted);border-color:rgba(138,154,170,.4);background:rgba(138,154,170,.08)}
.audit-sev-badge{display:inline-flex;align-items:center;gap:.25rem;padding:.12rem .45rem;border-radius:99px;font-size:.68rem;font-weight:700;letter-spacing:.03em;border:1px solid var(--sev-bd);background:var(--sev-bg);color:var(--sev);white-space:nowrap}
.audit-sev-emoji{font-size:.85rem;line-height:1}
.audit-sev-label{text-transform:uppercase}
.audit-sev-review{font-size:.75rem}
.audit-sev-backup{font-size:.75rem}
.audit-commit.sev-critical{border-color:rgba(248,81,73,.65);background:rgba(248,81,73,.08);position:relative}
.audit-commit.sev-critical[open]{border-color:#f85149}
.audit-commit.sev-critical::before{content:"";position:absolute;left:0;top:0;bottom:0;width:4px;background:#f85149}
.audit-commit.sev-high{border-color:rgba(255,140,66,.55);background:rgba(255,140,66,.06);position:relative}
.audit-commit.sev-high[open]{border-color:#ff8c42}
.audit-commit.sev-high::before{content:"";position:absolute;left:0;top:0;bottom:0;width:4px;background:#ff8c42}
.audit-commit.sev-medium{border-color:rgba(210,153,34,.4)}
.audit-commit.sev-medium[open]{border-color:rgba(210,153,34,.8)}
.audit-tag-line{display:inline-block;width:100%;font-weight:700;border-top:1px dashed var(--sev-bd);margin-top:.3rem;padding-top:.3rem;color:var(--sev)}
.audit-tag-line.sev-critical{background:rgba(248,81,73,.12)}
.audit-tag-line.sev-high{background:rgba(255,140,66,.12)}
.audit-tag-line.sev-medium{background:rgba(210,153,34,.10)}
.audit-tag-line.sev-low{background:rgba(63,185,80,.10)}
.audit-performer-line{display:inline-block;width:100%;font-weight:700;border-top:1px dashed var(--sev-bd);margin-top:.3rem;padding-top:.3rem;color:#7aa2f7;background:rgba(122,162,247,.10)}
.audit-commit.sev-hidden{display:none}
.audit-page-head{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.6rem}
.approve-all-form{margin-left:auto}
.btn-approve-all{background:rgba(63,185,80,.22);color:#fff;border:1px solid var(--ok);padding:.45rem .85rem;border-radius:8px;font-size:.78rem;font-weight:700;cursor:pointer;letter-spacing:.02em}
.btn-approve-all:hover{background:rgba(63,185,80,.34)}
.btn-approve-all:disabled{background:var(--card);color:var(--muted);border-color:var(--border);cursor:not-allowed}
.approve-form{display:inline-flex;margin-left:.25rem}
.btn-approve{background:rgba(63,185,80,.22);color:#fff;border:1px solid var(--ok);padding:.28rem .6rem;border-radius:6px;font-size:.72rem;font-weight:700;cursor:pointer;white-space:nowrap}
.btn-approve:hover{background:rgba(63,185,80,.34)}
.meta-approved{display:inline-flex;align-items:center;padding:.18rem .5rem;border-radius:6px;border:1px solid var(--border);background:var(--card-2);color:var(--muted);font-size:.6rem;font-weight:600;text-transform:uppercase;letter-spacing:.08em;white-space:nowrap;cursor:default}
.meta-approved:hover{border-color:var(--ok);color:var(--ok)}
.meta-approved .meta-label{opacity:.9}
@media(max-width:640px){.approve-all-form{margin-left:0;width:100%}.btn-approve-all{width:100%}.meta-approved{width:auto}}
@media(max-width:960px){.atd-grid{grid-template-columns:repeat(3,1fr)}}
@media(max-width:640px){.audit-stats{margin-left:0}.atd-grid{grid-template-columns:repeat(2,1fr)}.atd-legend{margin-left:0}.atd-reset{margin-left:0}.audit-sev-badge{margin-left:0}}
</style>`
