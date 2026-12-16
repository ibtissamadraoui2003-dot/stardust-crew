'use strict';
/*
 * Stardust Crew — client navigateur.
 *
 * Transport : WebSocket (ws://<serveur>:8080/ws). Un navigateur ne sait pas
 * ouvrir de connexion TCP brute : c'est pour cela que le serveur propose les
 * deux transports (TCP pour le client terminal, WebSocket pour le navigateur).
 *
 * Le serveur fait autorité : ce client n'envoie que la direction du jetpack
 * (message "input") et affiche les instantanés reçus 20 fois par seconde, en
 * interpolant les positions entre deux instantanés pour un rendu fluide.
 */

// ---------------------------------------------------------------- utilitaires
const $ = (sel) => document.querySelector(sel);
const COLORS = ['#5ef2ff', '#ff6ad5', '#7cf29c', '#ffad5c'];
const EMOTES = ['👋 Salut !', '🚀 Suivez-moi !', '🆘 À l’aide !', '⭐ Bien joué !'];
const RANK_COLS = { best: 'Meilleur', total: 'Total', wins: 'Victoires', avg: 'Moyenne' };
const FONT = '-apple-system, BlinkMacSystemFont, "SF Pro Display", "Segoe UI", system-ui, sans-serif';
const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch { /* stockage indisponible */ } },
};
const clamp = (v, a, b) => Math.max(a, Math.min(b, v));
const lerp = (a, b, t) => a + (b - a) * t;
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const ordinal = (n) => (n === 1 ? '1er' : n + 'e');
const fmtInt = (n) => Number(n || 0).toLocaleString('fr-FR');

function grade(total) {
  if (total >= 10000) return 'Amiral galactique';
  if (total >= 4000) return 'Commandant';
  if (total >= 1500) return 'Navigateur stellaire';
  if (total >= 300) return 'Pilote';
  return 'Cadet de l’espace';
}

function suitSVG(color) {
  // petit astronaute en pied (salle d'attente, fiche joueur)
  return `<rect x="6" y="19" width="8" height="15" rx="3" fill="#8f9ac8"/>
    <rect x="16.5" y="31" width="5" height="9" rx="2.5" fill="#cdd4f0"/><circle cx="19" cy="40" r="3" fill="${color}"/>
    <rect x="23.5" y="31" width="5" height="9" rx="2.5" fill="#eef2ff"/><circle cx="26" cy="40" r="3" fill="${color}"/>
    <rect x="14" y="21" width="16" height="13" rx="4.5" fill="#f4f6ff" stroke="#9aa6d8" stroke-width=".8"/>
    <rect x="20" y="24" width="7" height="5" rx="1.5" fill="${color}"/>
    <rect x="29" y="22" width="4.5" height="9" rx="2.2" fill="#f4f6ff" transform="rotate(-25 31 22)"/><circle cx="35" cy="29" r="2.6" fill="${color}"/>
    <circle cx="22" cy="13" r="10" fill="#eef3ff" stroke="${color}" stroke-width="1.8"/>
    <ellipse cx="25.3" cy="13" rx="6.2" ry="5.3" fill="${color}"/>
    <ellipse cx="23.6" cy="10.4" rx="2.2" ry="1.2" fill="#fff" opacity=".85"/>
    <line x1="17.5" y1="4.5" x2="15.5" y2="0.8" stroke="#c3cbee" stroke-width="1.2"/><circle cx="15.4" cy="1.4" r="1.6" fill="${color}"/>`;
}

// ---------------------------------------------------------------- état global
const S = {
  me: null,
  screen: 'login',
  sessions: [],
  session: null,
  countdown: 0,
  rankingBy: 'best',
  ranking: null,
  game: null,
  rtt: 0,
  pingId: 0,
  creds: null, // pseudo + mot de passe gardés EN MÉMOIRE pour se reconnecter après une coupure
  loggedIn: false,
};

// ---------------------------------------------------------------- réseau (WebSocket)
let ws = null;
let reconnectTimer = null;

function connect() {
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return;
  const url = (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/ws';
  ws = new WebSocket(url);
  ws.onopen = () => {
    setNet(true);
    if (S.creds) send('hello', { name: S.creds.name, password: S.creds.password, client: 'web' });
  };
  ws.onmessage = (e) => {
    let msg;
    try { msg = JSON.parse(e.data); } catch { return; }
    const h = handlers[msg.type];
    if (h) h(msg.data || {});
  };
  ws.onclose = () => {
    setNet(false);
    const wasLogged = S.loggedIn;
    S.loggedIn = false;
    if (S.game) { S.game.stop(); S.game = null; }
    if (S.creds && wasLogged) showOverlay('Connexion perdue — reconnexion...');
    clearTimeout(reconnectTimer);
    reconnectTimer = setTimeout(connect, 2000);
  };
}

function send(type, data) {
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify(data === undefined ? { type } : { type, data }));
  }
}

// Un ping par seconde : le serveur renvoie "t" tel quel, ce qui donne le temps
// d'aller-retour. Le RTT mesuré est transmis au ping suivant (enregistré dans MongoDB).
setInterval(() => send('ping', { id: ++S.pingId, t: Math.round(performance.now() * 1000), rtt: S.rtt }), 1000);

// ---------------------------------------------------------------- messages du serveur
const handlers = {
  welcome(d) {
    S.me = d.player;
    S.loggedIn = true;
    hideOverlay();
    $('#who').textContent = d.player.name;
    $('#login-error').textContent = '';
    renderMe();
    if (S.screen !== 'game') show('lobby');
    requestRanking();
    notice(d.created ? `Compte créé : bienvenue à bord, ${d.player.name} !` : `Bon retour, ${d.player.name} !`, true);
  },
  error(d) {
    if (!S.loggedIn) {
      hideOverlay();
      $('#login-error').textContent = d.message;
      S.creds = null;
      return;
    }
    if (d.code === 'replaced') {
      S.creds = null;
      showOverlay('Ce compte vient de se connecter depuis un autre client. Recharge la page pour revenir.');
      return;
    }
    notice(d.message);
  },
  pong(d) {
    if (d.t) S.rtt = Math.round((performance.now() * 1000 - d.t) / 10) / 100;
    $('#ping').textContent = `ping ${S.rtt.toFixed(1)} ms`;
  },
  sessions(d) {
    S.sessions = d.sessions || [];
    renderSessions();
  },
  session(d) {
    S.session = d;
    if (S.screen !== 'game') show('room');
    renderRoom();
  },
  left() {
    S.session = null;
    if (S.game) { S.game.stop(); S.game = null; }
    show('lobby');
  },
  countdown(d) {
    S.countdown = d.seconds;
    renderRoom();
    Sound.play('beep');
  },
  game_start(d) {
    S.countdown = 0;
    if (S.game) S.game.stop();
    show('game');
    S.game = new Game(d);
    Sound.play('go');
  },
  items(d) { if (S.game) S.game.onItems(d.items || []); },
  state(d) { if (S.game) S.game.onState(d); },
  event(d) { if (S.game) S.game.onEvent(d); },
  emote(d) { if (S.game) S.game.onEmote(d); },
  game_over(d) {
    if (S.game) { S.game.stop(); S.game = null; }
    S.session = null;
    renderResults(d);
    show('results');
    requestRanking();
    Sound.play(d.missionSuccess ? 'win' : 'end');
  },
  ranking(d) {
    S.ranking = d;
    renderRanking();
    if (d.you && S.me) {
      Object.assign(S.me.stats, { best: d.you.best, total: d.you.total, games: d.you.games, wins: d.you.wins, missions: d.you.missions });
      renderMe();
    }
  },
};

// ---------------------------------------------------------------- écrans
function show(name) {
  document.querySelectorAll('.screen').forEach((s) => s.classList.toggle('active', s.id === 'screen-' + name));
  S.screen = name;
}
function setNet(ok) { $('#net-dot').classList.toggle('off', !ok); }
function showOverlay(msg) { $('#net-msg').textContent = msg; $('#net-overlay').classList.add('show'); }
function hideOverlay() { $('#net-overlay').classList.remove('show'); }
let noticeTimer = null;
function notice(msg, ok = false) {
  const n = $('#notice');
  n.textContent = msg;
  n.classList.toggle('ok', ok);
  n.classList.add('show');
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => n.classList.remove('show'), 3500);
}
function requestRanking() { send('ranking', { by: S.rankingBy, limit: 10 }); }

// ---- connexion
$('#name').value = store.get('stardust.name') || '';
$('#login-form').addEventListener('submit', (e) => {
  e.preventDefault();
  const name = $('#name').value.trim();
  const password = $('#password').value;
  if (!/^[\p{L}\p{N}_-]{3,16}$/u.test(name)) { $('#login-error').textContent = 'Pseudo : 3 à 16 lettres, chiffres, _ ou -'; return; }
  if (password.length < 3) { $('#login-error').textContent = 'Mot de passe : 3 caractères minimum'; return; }
  store.set('stardust.name', name);
  S.creds = { name, password };
  $('#login-error').textContent = '';
  Sound.unlock();
  if (ws && ws.readyState === WebSocket.OPEN) send('hello', { name, password, client: 'web' });
  else { showOverlay('Connexion au serveur...'); connect(); }
});

// ---- lobby
function renderMe() {
  if (!S.me) return;
  const st = S.me.stats || {};
  $('#me-name').textContent = S.me.name;
  $('#me-grade').textContent = grade(st.total || 0);
  $('#me-suit').innerHTML = suitSVG(COLORS[0]);
  const stat = (v, l) => `<div class="stat"><b>${fmtInt(v)}</b><span>${l}</span></div>`;
  $('#me-stats').innerHTML = stat(st.best, 'meilleur score') + stat(st.total, 'score total') + stat(st.games, 'parties') +
    stat(st.wins, 'victoires') + stat(st.missions, 'missions');
}

function renderSessions() {
  const box = $('#session-list');
  if (!S.sessions.length) {
    box.innerHTML = '<div class="empty">Aucune session pour l’instant. Crée la tienne ou lance une partie rapide !</div>';
    return;
  }
  box.innerHTML = S.sessions.map((s) => {
    const pips = Array.from({ length: s.maxPlayers }, (_, i) => {
      const p = s.players.find((x) => x.slot === i);
      return `<span class="pip" style="background:${p ? COLORS[i] : 'transparent'}"></span>`;
    }).join('');
    const transports = [...new Set(s.players.map((p) => p.transport.toUpperCase()))].join(' + ');
    const open = s.status === 'waiting' && s.players.length < s.maxPlayers;
    const label = { waiting: 'complète', countdown: 'départ...', playing: 'en jeu' }[s.status] || s.status;
    return `<div class="session">
      <div class="code">${esc(s.code)}</div>
      <div><div class="title">${esc(s.name)}</div>
        <div class="sub">hôte : ${esc(s.host)} · ${s.players.length}/${s.maxPlayers} · ${esc(transports)}</div></div>
      <div class="pips">${pips}</div>
      <div>${open ? `<button class="btn" data-join="${esc(s.code)}">Rejoindre</button>` : `<span class="state ${s.status}">${label}</span>`}</div>
    </div>`;
  }).join('');
}
$('#session-list').addEventListener('click', (e) => {
  const b = e.target.closest('[data-join]');
  if (b) send('join_session', { code: b.dataset.join });
});
$('#create-form').addEventListener('submit', (e) => {
  e.preventDefault();
  send('create_session', { name: $('#session-name').value.trim(), maxPlayers: Number($('#session-max').value) });
});
$('#join-form').addEventListener('submit', (e) => {
  e.preventDefault();
  const code = $('#join-code').value.trim().toUpperCase();
  if (code.length === 4) send('join_session', { code });
  else notice('Le code d’une session fait 4 caractères.');
});
$('#quick-btn').addEventListener('click', () => send('quick_join'));
$('#ranking-tabs').addEventListener('click', (e) => {
  const t = e.target.closest('[data-by]');
  if (!t) return;
  S.rankingBy = t.dataset.by;
  document.querySelectorAll('#ranking-tabs .tab').forEach((x) => x.classList.toggle('active', x === t));
  requestRanking();
});
setInterval(() => { if (S.loggedIn && S.screen === 'lobby') requestRanking(); }, 15000);

function renderRanking() {
  const d = S.ranking;
  if (!d) return;
  $('#rank-col').textContent = RANK_COLS[d.by] || 'Score';
  const val = (r) => fmtInt({ best: r.best, total: r.total, wins: r.wins, avg: r.avg }[d.by]);
  const medal = (p) => ['🥇', '🥈', '🥉'][p - 1] || p;
  const row = (r) => `<tr class="${S.me && r.id === S.me.id ? 'mine' : ''}">
      <td class="medal">${medal(r.pos)}</td>
      <td>${esc(r.name)} ${r.isBot ? '<span class="badge bot">bot</span>' : ''}</td>
      <td class="small muted">${esc(r.grade)}</td><td class="num"><b>${val(r)}</b></td><td class="num">${r.games}</td></tr>`;
  let html = d.rows.map(row).join('');
  if (!d.rows.length) html = '<tr><td colspan="5" class="muted">Personne n’a encore terminé de partie. À toi de jouer !</td></tr>';
  if (d.you && !d.rows.some((r) => r.id === d.you.id)) html += '<tr><td colspan="5" class="muted small">…</td></tr>' + row(d.you);
  $('#ranking-body').innerHTML = html;
}

// ---- salle d'attente
function renderRoom() {
  const s = S.session;
  if (!s) return;
  const host = S.me && s.hostId === S.me.id;
  $('#room-name').textContent = s.name;
  $('#room-code').textContent = s.code;
  const free = s.maxPlayers - s.players.length;
  $('#bot-cmd').textContent = `go run ./cmd/client -bots ${Math.max(1, free)} -join ${s.code}`;
  $('#bot-hint').hidden = free <= 0 || s.status !== 'waiting';
  let slots = '';
  for (let i = 0; i < s.maxPlayers; i++) {
    const p = s.players.find((x) => x.slot === i);
    if (!p) { slots += '<div class="slot free">place libre</div>'; continue; }
    slots += `<div class="slot" style="border-color:${COLORS[i]}55">
      <svg class="suit" viewBox="0 0 44 44">${suitSVG(COLORS[i])}</svg>
      <div><div class="pname" style="color:${COLORS[i]}">${esc(p.name)}${S.me && p.id === S.me.id ? ' (toi)' : ''}</div>
      <div class="pmeta"><span class="badge ${p.transport}">${p.transport === 'ws' ? 'WebSocket' : 'TCP'}</span>
        <span>ping ${Number(p.rtt).toFixed(1)} ms</span>${p.isBot ? '<span class="badge bot">bot</span>' : ''}
        ${p.host ? '<span class="crown">★ HÔTE</span>' : ''}</div></div></div>`;
  }
  $('#room-slots').innerHTML = slots;
  const counting = s.status === 'countdown';
  const cd = $('#room-countdown');
  cd.hidden = !counting;
  cd.textContent = S.countdown > 0 ? `Départ dans ${S.countdown}…` : 'Départ !';
  $('#start-btn').hidden = !host;
  $('#start-btn').disabled = s.status !== 'waiting';
  $('#room-status').textContent = `${s.players.length}/${s.maxPlayers} astronaute(s) à bord`;
  $('#start-hint').textContent = counting ? '' : host
    ? 'Tu es l’hôte : lance quand tu veux (départ automatique si la session est complète).'
    : 'En attente de l’hôte (départ automatique si la session est complète).';
}
$('#start-btn').addEventListener('click', () => send('start_session'));
$('#leave-btn').addEventListener('click', () => send('leave_session'));
$('#code-box').addEventListener('click', () => {
  if (!S.session) return;
  const code = S.session.code;
  (navigator.clipboard ? navigator.clipboard.writeText(code) : Promise.reject())
    .then(() => { $('#copy-hint').textContent = 'copié !'; })
    .catch(() => { $('#copy-hint').textContent = code; });
  setTimeout(() => { $('#copy-hint').textContent = 'cliquer pour copier'; }, 1800);
});

// ---- résultats
function renderResults(o) {
  const reasons = { time_up: 'temps écoulé', all_left: 'tout l’équipage est parti', server_stop: 'arrêt du serveur' };
  $('#res-title').textContent = o.name;
  $('#res-mission').innerHTML = (o.missionSuccess
    ? `<span class="mission-ok">✓ MISSION ACCOMPLIE</span> — équipe ${fmtInt(o.teamScore)} / ${fmtInt(o.missionGoal)} · +100 pts pour chaque astronaute`
    : `<span class="mission-ko">✗ Objectif manqué</span> — équipe ${fmtInt(o.teamScore)} / ${fmtInt(o.missionGoal)}`)
    + ` <span class="muted">(${reasons[o.reason] || o.reason}, ${Math.round(o.duration)} s)</span>`;
  const r = o.results || [];
  const order = [r[1], r[0], r[2]];
  const heights = [96, 140, 70];
  $('#res-podium').innerHTML = order.map((p, i) => {
    if (!p) return '<div class="step"></div>';
    const medal = ['🥈', '🥇', '🥉'][i];
    return `<div class="step"><div class="who" style="color:${COLORS[p.slot % 4]}">${esc(p.name)}</div>
      <div class="pts">${fmtInt(p.score)}</div>
      <div class="block" style="height:${heights[i]}px;border-color:${COLORS[p.slot % 4]}66">${medal}</div></div>`;
  }).join('');
  $('#res-body').innerHTML = r.map((p) => `<tr class="${S.me && p.id === S.me.id ? 'mine' : ''}">
      <td>${ordinal(p.place)}${p.won ? ' 🏆' : ''}</td>
      <td style="color:${COLORS[p.slot % 4]}"><b>${esc(p.name)}</b> ${p.isBot ? '<span class="badge bot">bot</span>' : ''}
        ${p.leftEarly ? '<span class="muted small">(parti)</span>' : ''}
        ${p.newBest ? '<span class="newbest">NOUVEAU RECORD</span>' : ''}</td>
      <td class="num"><b>${fmtInt(p.score)}</b></td><td class="num">${p.dust}</td><td class="num">${p.crystals}</td>
      <td class="num">${p.comets}</td><td class="num">${p.deposits}</td><td class="num">${p.hits + p.blackHoles}</td>
      <td><span class="badge ${p.transport}">${p.transport === 'ws' ? 'WebSocket' : 'TCP'}</span></td>
      <td class="num">${p.rtt && p.rtt.samples ? p.rtt.avg.toFixed(2) + ' ms' : '—'}</td></tr>`).join('');
  const mine = S.me && r.find((p) => p.id === S.me.id);
  let saved = o.saved
    ? 'Résultats enregistrés : scores et classement dans <b>MySQL</b>, rapport et journal dans <b>MongoDB</b>.'
    : '<span style="color:var(--red)">⚠ Résultats non enregistrés (base de données indisponible).</span>';
  if (mine && mine.rankPos) saved += ` Tu es <b>${ordinal(mine.rankPos)}</b> au classement général.`;
  $('#res-saved').innerHTML = saved;
}
$('#res-lobby').addEventListener('click', () => { show('lobby'); send('list_sessions'); requestRanking(); });
$('#res-again').addEventListener('click', () => send('quick_join'));

// ---------------------------------------------------------------- sons (Web Audio)
const Sound = {
  ctx: null,
  on: store.get('stardust.sound') !== 'off',
  unlock() {
    if (!this.ctx) {
      try { this.ctx = new (window.AudioContext || window.webkitAudioContext)(); } catch { this.ctx = null; }
    }
    if (this.ctx && this.ctx.state === 'suspended') this.ctx.resume();
  },
  toggle() { this.on = !this.on; store.set('stardust.sound', this.on ? 'on' : 'off'); },
  tone(f, d, type = 'sine', v = 0.06, delay = 0, f2 = null) {
    const c = this.ctx;
    const t0 = c.currentTime + delay;
    const o = c.createOscillator();
    const g = c.createGain();
    o.type = type;
    o.frequency.setValueAtTime(f, t0);
    if (f2) o.frequency.exponentialRampToValueAtTime(f2, t0 + d);
    g.gain.setValueAtTime(0.0001, t0);
    g.gain.exponentialRampToValueAtTime(v, t0 + 0.012);
    g.gain.exponentialRampToValueAtTime(0.0001, t0 + d);
    o.connect(g).connect(c.destination);
    o.start(t0);
    o.stop(t0 + d + 0.03);
  },
  noise(d, v = 0.08) {
    const c = this.ctx;
    const len = Math.floor(c.sampleRate * d);
    const buf = c.createBuffer(1, len, c.sampleRate);
    const data = buf.getChannelData(0);
    for (let i = 0; i < len; i++) data[i] = (Math.random() * 2 - 1) * (1 - i / len);
    const s = c.createBufferSource();
    const g = c.createGain();
    s.buffer = buf;
    g.gain.value = v;
    s.connect(g).connect(c.destination);
    s.start();
  },
  play(name) {
    if (!this.on || !this.ctx) return;
    try {
      switch (name) {
        case 'collect': this.tone(988, 0.08, 'triangle', 0.05); this.tone(1319, 0.08, 'triangle', 0.04, 0.05); break;
        case 'crystal': [880, 1175, 1568].forEach((f, i) => this.tone(f, 0.12, 'sine', 0.05, i * 0.05)); break;
        case 'bubble': this.tone(420, 0.16, 'sine', 0.05, 0, 900); break;
        case 'deposit': [523, 659, 784, 1047].forEach((f, i) => this.tone(f, 0.14, 'triangle', 0.06, i * 0.06)); break;
        case 'hit': this.noise(0.25, 0.1); this.tone(170, 0.25, 'sawtooth', 0.05, 0, 60); break;
        case 'hole': this.tone(320, 0.6, 'sine', 0.07, 0, 40); break;
        case 'comet': [784, 988, 1175, 1568].forEach((f, i) => this.tone(f, 0.1, 'square', 0.03, i * 0.07)); break;
        case 'win': [523, 659, 784, 1047, 1319].forEach((f, i) => this.tone(f, 0.18, 'triangle', 0.06, i * 0.09)); break;
        case 'end': [659, 523, 392].forEach((f, i) => this.tone(f, 0.22, 'triangle', 0.05, i * 0.12)); break;
        case 'nova': this.tone(110, 0.9, 'sawtooth', 0.04, 0, 55); this.noise(0.6, 0.05); break;
        case 'beep': this.tone(660, 0.12, 'square', 0.035); break;
        case 'go': this.tone(990, 0.25, 'square', 0.04); break;
        case 'emote': this.tone(1200, 0.06, 'sine', 0.03); break;
        default: break;
      }
    } catch { /* audio indisponible */ }
  },
};

// ---------------------------------------------------------------- la partie
function roundRectPath(ctx, x, y, w, h, r) {
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.arcTo(x + w, y, x + w, y + h, r);
  ctx.arcTo(x + w, y + h, x, y + h, r);
  ctx.arcTo(x, y + h, x, y, r);
  ctx.arcTo(x, y, x + w, y, r);
  ctx.closePath();
}

function angleLerp(a, b, t) {
  let d = b - a;
  while (d > Math.PI) d -= 2 * Math.PI;
  while (d < -Math.PI) d += 2 * Math.PI;
  return a + d * t;
}

class Game {
  constructor(start) {
    this.start = start;
    this.W = start.width;
    this.H = start.height;
    this.me = start.you;
    this.info = new Map(start.players.map((p) => [p.id, p]));
    this.prev = null;
    this.cur = null;
    this.curAt = 0;
    this.tickMs = 1000 / (start.tickRate || 20);
    this.items = [];
    this.itemsAt = performance.now();
    this.seen = new Map();
    this.parts = [];
    this.floaters = [];
    this.emotes = new Map();
    this.faces = new Map(); // côté vers lequel regarde chaque astronaute
    this.tilts = new Map(); // inclinaison de chaque astronaute
    this.rocks = new Map();
    this.shake = 0;
    this.keys = new Set();
    this.sent = { dx: 0, dy: 0, boost: false };
    this.hud = {};
    this.lastBoard = 0;
    this.canvas = $('#game');
    this.ctx = this.canvas.getContext('2d');
    this.twinkles = Array.from({ length: 70 }, () => ({
      x: Math.random() * this.W, y: Math.random() * this.H, r: 0.5 + Math.random() * 1.3, p: Math.random() * 6.3, s: 0.6 + Math.random() * 2,
    }));
    this.running = true;
    this.last = performance.now();
    this.onResize = () => this.resize();
    this.onKeyDown = (e) => this.key(e, true);
    this.onKeyUp = (e) => this.key(e, false);
    this.onBlur = () => { this.keys.clear(); this.sendInput(); };
    window.addEventListener('resize', this.onResize);
    window.addEventListener('keydown', this.onKeyDown);
    window.addEventListener('keyup', this.onKeyUp);
    window.addEventListener('blur', this.onBlur);
    $('#feed').innerHTML = '';
    $('#hud-phase').hidden = true;
    this.resize();
    requestAnimationFrame((t) => this.frame(t));
  }

  stop() {
    this.running = false;
    window.removeEventListener('resize', this.onResize);
    window.removeEventListener('keydown', this.onKeyDown);
    window.removeEventListener('keyup', this.onKeyUp);
    window.removeEventListener('blur', this.onBlur);
  }

  // ---- dimensions : le monde (1000 × 600) est mis à l'échelle de la fenêtre
  resize() {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const w = this.canvas.clientWidth || window.innerWidth;
    const h = this.canvas.clientHeight || window.innerHeight;
    this.canvas.width = Math.round(w * dpr);
    this.canvas.height = Math.round(h * dpr);
    this.dpr = dpr;
    this.scale = Math.min(w / this.W, h / this.H);
    this.ox = (w - this.W * this.scale) / 2;
    this.oy = (h - this.H * this.scale) / 2;
    this.bg = this.makeBackground();
  }

  makeBackground() {
    const c = document.createElement('canvas');
    c.width = this.canvas.width;
    c.height = this.canvas.height;
    const g = c.getContext('2d');
    const w = c.width;
    const h = c.height;
    const sky = g.createRadialGradient(w * 0.5, h * 0.45, 0, w * 0.5, h * 0.5, Math.max(w, h) * 0.75);
    sky.addColorStop(0, '#111a3e');
    sky.addColorStop(0.55, '#070b1d');
    sky.addColorStop(1, '#02030a');
    g.fillStyle = sky;
    g.fillRect(0, 0, w, h);
    const blobs = [[0.18, 0.25, 0.36, 'rgba(185,140,255,0.17)'], [0.82, 0.72, 0.42, 'rgba(94,242,255,0.10)'],
      [0.66, 0.14, 0.3, 'rgba(255,106,213,0.11)'], [0.3, 0.86, 0.32, 'rgba(80,120,255,0.13)'], [0.92, 0.2, 0.22, 'rgba(255,173,92,0.07)']];
    for (const [x, y, r, col] of blobs) {
      const rg = g.createRadialGradient(x * w, y * h, 0, x * w, y * h, r * Math.max(w, h));
      rg.addColorStop(0, col);
      rg.addColorStop(1, 'rgba(0,0,0,0)');
      g.fillStyle = rg;
      g.fillRect(0, 0, w, h);
    }
    for (let i = 0; i < 420; i++) {
      const s = Math.random() * 1.3 * this.dpr;
      g.fillStyle = `rgba(220,230,255,${0.12 + Math.random() * 0.5})`;
      g.fillRect(Math.random() * w, Math.random() * h, s, s);
    }
    g.strokeStyle = 'rgba(126,156,255,0.28)';
    g.lineWidth = 1.5 * this.dpr;
    g.strokeRect(this.ox * this.dpr, this.oy * this.dpr, this.W * this.scale * this.dpr, this.H * this.scale * this.dpr);
    return c;
  }

  // ---- clavier : ZQSD (AZERTY) = WASD (QWERTY) car on lit la position physique (e.code)
  key(e, down) {
    const code = e.code;
    const steer = ['KeyW', 'KeyA', 'KeyS', 'KeyD', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'ShiftLeft', 'ShiftRight'];
    if (steer.includes(code)) {
      e.preventDefault();
      if (down) this.keys.add(code); else this.keys.delete(code);
      this.sendInput();
      return;
    }
    if (!down || e.repeat) return;
    if (/^Digit[1-4]$/.test(code) || /^Numpad[1-4]$/.test(code)) { send('emote', { id: Number(code.slice(-1)) - 1 }); return; }
    if (code === 'KeyM') { Sound.toggle(); this.toast(Sound.on ? '🔊 Son activé' : '🔇 Son coupé', '#8f99c6'); return; }
    if (code === 'Escape') {
      const ok = window.confirm('Quitter la partie ? Ton score actuel sera enregistré.');
      this.keys.clear();
      this.sendInput();
      if (ok) send('leave_session');
    }
  }

  sendInput() {
    const k = this.keys;
    const dx = (k.has('KeyD') || k.has('ArrowRight') ? 1 : 0) - (k.has('KeyA') || k.has('ArrowLeft') ? 1 : 0);
    const dy = (k.has('KeyS') || k.has('ArrowDown') ? 1 : 0) - (k.has('KeyW') || k.has('ArrowUp') ? 1 : 0);
    const boost = k.has('ShiftLeft') || k.has('ShiftRight');
    if (dx === this.sent.dx && dy === this.sent.dy && boost === this.sent.boost) return;
    this.sent = { dx, dy, boost };
    send('input', { dx, dy, boost });
  }

  // ---- messages
  onState(st) {
    this.prev = this.cur || st;
    this.cur = st;
    this.curAt = performance.now();
    this.updateHud(st);
  }

  onItems(list) {
    const now = performance.now();
    for (const it of list) if (!this.seen.has(it.id)) this.seen.set(it.id, now);
    this.items = list;
    this.itemsAt = now;
  }

  onEmote(d) {
    this.emotes.set(d.playerId, { id: d.id, at: performance.now() });
    Sound.play('emote');
  }

  onEvent(ev) {
    const mine = ev.playerId === this.me;
    const name = ev.name || '';
    const full = ev.count >= this.start.cargoMax;
    switch (ev.kind) {
      case 'collect':
        this.burst(ev.x, ev.y, 8, ev.item === 'crystal' ? '#b98cff' : '#ffe066', 70, 2);
        if (mine) Sound.play(ev.item === 'crystal' ? 'crystal' : 'collect');
        if (ev.item === 'crystal') this.toast(`◆ ${name} ramasse un cristal de quasar`, '#c9a8ff');
        break;
      case 'bubble':
        this.burst(ev.x, ev.y, 10, '#7de9ff', 70, 2);
        if (mine) Sound.play('bubble');
        break;
      case 'deposit':
        this.floater(ev.x, ev.y - 22, '+' + ev.value, '#ffd166', full ? 1.5 : 1.1);
        this.burst(ev.x, ev.y, full ? 34 : 18, '#ffd166', 130, 2.6);
        this.toast(`${name} dépose ${ev.count} objet${ev.count > 1 ? 's' : ''} : +${ev.value}${full ? ' — soute pleine ×1,5 !' : ''}`, '#7cf29c');
        if (mine) Sound.play('deposit');
        break;
      case 'hit':
        this.burst(ev.x, ev.y, 24, '#ff8a5c', 170, 3);
        this.toast(`☄ ${name} percuté par un météore ! ${ev.count} objet(s) renversé(s)`, '#ff8a8a');
        if (mine) { this.shake = 12; Sound.play('hit'); }
        break;
      case 'blackhole':
        this.burst(ev.x, ev.y, 30, '#b98cff', 150, 3);
        this.toast(`🕳 ${name} aspiré par le trou noir ! (-15)`, '#ff8a8a');
        if (mine) { this.shake = 16; Sound.play('hole'); }
        break;
      case 'asphyxia':
        this.toast(`🫧 ${name} à court d’oxygène ! Rapatrié à la station (-15)`, '#ff8a8a');
        if (mine) { this.shake = 8; Sound.play('hit'); }
        break;
      case 'crystal_spawn':
        this.burst(ev.x, ev.y, 14, '#b98cff', 90, 2);
        break;
      case 'comet_spawn':
        this.banner('COMÈTE DORÉE', 'Attrape-la : +100 points !', '#ffd166');
        Sound.play('comet');
        break;
      case 'comet':
        this.burst(ev.x, ev.y, 44, '#ffd166', 220, 3);
        this.floater(ev.x, ev.y - 22, '+100', '#ffd166', 1.7);
        this.toast(`★ ${name} attrape la comète dorée : +100 !`, '#ffd166');
        if (mine) Sound.play('win');
        break;
      case 'mission':
        this.banner('MISSION ACCOMPLIE', '+100 points pour chaque astronaute en fin de partie', '#7cf29c');
        Sound.play('win');
        break;
      case 'supernova':
        this.banner('SUPERNOVA !', 'Le trou noir grossit, les météores pleuvent…', '#ff5d73');
        this.shake = 10;
        Sound.play('nova');
        break;
      case 'player_left':
        this.toast(`${name} a quitté la partie`, '#8f99c6');
        break;
      default: break;
    }
  }

  // ---- effets
  burst(x, y, n, color, speed, size) {
    for (let i = 0; i < n; i++) {
      const a = Math.random() * Math.PI * 2;
      const v = speed * (0.3 + Math.random() * 0.7);
      const life = 0.4 + Math.random() * 0.5;
      this.parts.push({ x, y, vx: Math.cos(a) * v, vy: Math.sin(a) * v, life, max: life, color, size: size * (0.5 + Math.random()) });
    }
  }

  floater(x, y, text, color, scale = 1) { this.floaters.push({ x, y, text, color, scale, life: 1.3 }); }

  toast(text, color) {
    const box = $('#feed');
    const d = document.createElement('div');
    d.className = 'toast';
    d.style.color = color || '';
    d.textContent = text;
    box.appendChild(d);
    while (box.children.length > 4) box.firstChild.remove();
    setTimeout(() => d.classList.add('out'), 4200);
    setTimeout(() => d.remove(), 4900);
  }

  banner(title, sub, color) {
    const b = $('#banner');
    b.querySelector('b').textContent = title;
    b.querySelector('b').style.color = color;
    b.querySelector('b').style.textShadow = `0 0 30px ${color}`;
    b.querySelector('span').textContent = sub;
    b.classList.remove('show');
    void b.offsetWidth; // relance l'animation CSS
    b.classList.add('show');
  }

  // ---- HUD (HTML par-dessus le canvas)
  set(id, prop, value) {
    const key = id + prop;
    if (this.hud[key] === value) return;
    this.hud[key] = value;
    const el = document.getElementById(id);
    if (prop === 'text') el.textContent = value;
    else if (prop === 'html') el.innerHTML = value;
    else if (prop === 'width') el.firstElementChild.style.width = value;
    else el.classList.toggle(prop, value);
  }

  updateHud(st) {
    const me = st.players.find((p) => p.id === this.me);
    if (me && !me.gone) {
      this.set('hud-score', 'text', fmtInt(me.score));
      let cargo = '';
      for (let i = 0; i < this.start.cargoMax; i++) {
        const c = me.cargo[i];
        cargo += c === 'c' ? '<i class="c">◆</i>' : c === 'd' ? '<i class="d">✦</i>' : '<i></i>';
      }
      this.set('hud-cargo', 'html', cargo);
      this.set('hud-o2', 'width', clamp(me.o2, 0, 100) + '%');
      this.set('hud-o2', 'low', me.o2 < 30);
      this.set('hud-o2-val', 'text', Math.round(me.o2) + ' %');
      this.set('hud-boost', 'text', me.boost ? 'TURBO !' : 'turbo : Maj');
      this.set('hud-dock', 'text', me.docked ? 'amarré ✓' : me.stun > 0 ? 'étourdi…' : '');
    }
    const left = Math.max(0, Math.ceil(st.left));
    this.set('hud-timer', 'text', `${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}`);
    this.set('hud-timer', 'danger', st.left <= 20);
    this.set('hud-team', 'text', `${fmtInt(st.team)} / ${fmtInt(st.goal)}`);
    this.set('hud-mission', 'width', clamp((st.team / Math.max(1, st.goal)) * 100, 0, 100) + '%');
    this.set('hud-mission', 'done', st.mission);
    if ((st.phase === 'supernova') === $('#hud-phase').hidden) $('#hud-phase').hidden = st.phase !== 'supernova';
    const now = performance.now();
    if (now - this.lastBoard > 250) {
      this.lastBoard = now;
      const rows = [...st.players].sort((a, b) => b.score - a.score).map((p) => {
        const i = this.info.get(p.id) || { name: '?', slot: 0, transport: 'ws' };
        return `<div class="board-row ${p.gone ? 'gone' : ''}"><span class="sw" style="background:${COLORS[i.slot % 4]}"></span>
          <span>${esc(i.name)}${p.id === this.me ? ' <span class="muted">(toi)</span>' : ''}<div class="meta">${i.transport === 'ws' ? 'WebSocket' : 'TCP'} · ${p.gone ? 'parti' : Number(p.rtt).toFixed(1) + ' ms'}</div></span>
          <b>${fmtInt(p.score)}</b></div>`;
      });
      this.set('hud-board', 'html', rows.join(''));
    }
  }

  // ---- rendu
  frame(now) {
    if (!this.running) return;
    const dt = Math.min(0.05, (now - this.last) / 1000);
    this.last = now;
    this.draw(now, dt);
    requestAnimationFrame((t) => this.frame(t));
  }

  lerpList(prevList, curList, a) {
    const m = new Map((prevList || []).map((o) => [o.id, o]));
    return (curList || []).map((o) => {
      const p = m.get(o.id);
      if (!p || Math.hypot(o.x - p.x, o.y - p.y) > 80) return o; // téléportation : pas d'interpolation
      return { ...o, x: lerp(p.x, o.x, a), y: lerp(p.y, o.y, a) };
    });
  }

  draw(now, dt) {
    const ctx = this.ctx;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.drawImage(this.bg, 0, 0);
    if (!this.cur) return;
    const a = clamp((now - this.curAt) / this.tickMs, 0, 1);
    let sx = 0;
    let sy = 0;
    if (this.shake > 0) {
      sx = (Math.random() - 0.5) * this.shake;
      sy = (Math.random() - 0.5) * this.shake;
      this.shake = Math.max(0, this.shake - dt * 40);
    }
    const k = this.dpr * this.scale;
    ctx.setTransform(k, 0, 0, k, this.dpr * (this.ox + sx), this.dpr * (this.oy + sy));
    ctx.save();
    ctx.beginPath();
    ctx.rect(0, 0, this.W, this.H);
    ctx.clip();
    const t = now / 1000;
    this.drawTwinkles(ctx, t);
    const ph = this.prev.hole;
    const ch = this.cur.hole;
    this.drawHole(ctx, { x: lerp(ph.x, ch.x, a), y: lerp(ph.y, ch.y, a), core: ch.core, range: ch.range }, t);
    this.drawStation(ctx, t);
    this.drawItems(ctx, t, now);
    this.drawComets(ctx, this.lerpList(this.prev.comets, this.cur.comets, a));
    this.drawMeteors(ctx, this.lerpList(this.prev.meteors, this.cur.meteors, a), t);
    const players = this.lerpList(this.prev.players, this.cur.players, a);
    this.drawGuide(ctx, players, t);
    for (const p of players) if (!p.gone) this.drawAstronaut(ctx, p, t, now);
    this.drawEffects(ctx, dt);
    ctx.restore();
  }

  drawTwinkles(ctx, t) {
    for (const s of this.twinkles) {
      ctx.globalAlpha = 0.25 + 0.75 * Math.abs(Math.sin(t * s.s + s.p));
      ctx.fillStyle = '#e8eeff';
      ctx.beginPath();
      ctx.arc(s.x, s.y, s.r, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.globalAlpha = 1;
  }

  drawHole(ctx, h, t) {
    const nova = this.cur.phase === 'supernova';
    ctx.save();
    ctx.translate(h.x, h.y);
    const ag = ctx.createRadialGradient(0, 0, h.core, 0, 0, h.range);
    ag.addColorStop(0, nova ? 'rgba(255,80,90,0.20)' : 'rgba(140,90,255,0.15)');
    ag.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.fillStyle = ag;
    ctx.beginPath();
    ctx.arc(0, 0, h.range, 0, Math.PI * 2);
    ctx.fill();
    ctx.setLineDash([3, 10]);
    ctx.strokeStyle = nova ? 'rgba(255,93,115,0.28)' : 'rgba(185,140,255,0.2)';
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.arc(0, 0, h.range, 0, Math.PI * 2);
    ctx.stroke();
    ctx.setLineDash([]);
    const glow = ctx.createRadialGradient(0, 0, h.core * 0.8, 0, 0, h.core * 2.8);
    glow.addColorStop(0, nova ? 'rgba(255,90,80,0.6)' : 'rgba(255,150,80,0.45)');
    glow.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.fillStyle = glow;
    ctx.beginPath();
    ctx.arc(0, 0, h.core * 2.8, 0, Math.PI * 2);
    ctx.fill();
    for (let i = 0; i < 16; i++) { // disque d'accrétion
      const ring = i % 5;
      const r = h.core * (1.22 + ring * 0.27);
      const s = t * (2.4 - ring * 0.32) + i * 0.9;
      ctx.strokeStyle = i % 2
        ? (nova ? 'rgba(255,130,90,0.8)' : 'rgba(255,175,95,0.72)')
        : (nova ? 'rgba(255,60,95,0.65)' : 'rgba(185,120,255,0.68)');
      ctx.lineWidth = 2.3 - ring * 0.32;
      ctx.beginPath();
      ctx.arc(0, 0, r, s, s + 1.0 + (i % 3) * 0.45);
      ctx.stroke();
    }
    ctx.fillStyle = '#000';
    ctx.beginPath();
    ctx.arc(0, 0, h.core, 0, Math.PI * 2);
    ctx.fill();
    ctx.strokeStyle = nova ? 'rgba(255,210,190,0.95)' : 'rgba(255,232,205,0.9)';
    ctx.lineWidth = 1.6;
    ctx.beginPath();
    ctx.arc(0, 0, h.core + 0.8, 0, Math.PI * 2);
    ctx.stroke();
    if (nova) {
      ctx.strokeStyle = 'rgba(255,93,115,0.5)';
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.arc(0, 0, h.core * 1.7 + Math.sin(t * 7) * 4, 0, Math.PI * 2);
      ctx.stroke();
    }
    ctx.restore();
  }

  drawStation(ctx, t) {
    const s = this.start.station;
    const me = this.cur.players.find((p) => p.id === this.me);
    const docked = me && me.docked;
    ctx.save();
    ctx.translate(s.x, s.y);
    ctx.fillStyle = docked ? 'rgba(94,242,255,0.11)' : 'rgba(94,242,255,0.04)';
    ctx.beginPath();
    ctx.arc(0, 0, s.dock, 0, Math.PI * 2);
    ctx.fill();
    ctx.setLineDash([7, 9]);
    ctx.lineDashOffset = -t * 12;
    ctx.lineWidth = 1.6;
    ctx.strokeStyle = docked ? 'rgba(94,242,255,0.95)' : 'rgba(94,242,255,0.42)';
    ctx.stroke();
    ctx.setLineDash([]);
    const halo = ctx.createRadialGradient(0, 0, 10, 0, 0, 72);
    halo.addColorStop(0, 'rgba(120,200,255,0.25)');
    halo.addColorStop(1, 'rgba(120,200,255,0)');
    ctx.fillStyle = halo;
    ctx.beginPath();
    ctx.arc(0, 0, 72, 0, Math.PI * 2);
    ctx.fill();
    ctx.rotate(t * 0.15);
    for (const side of [-1, 1]) { // panneaux solaires
      ctx.save();
      ctx.scale(side, 1);
      ctx.fillStyle = '#9aa6d8';
      ctx.fillRect(22, -2.5, 11, 5);
      const pg = ctx.createLinearGradient(33, -12, 61, 12);
      pg.addColorStop(0, '#1f4fa8');
      pg.addColorStop(1, '#4b8cf0');
      ctx.fillStyle = pg;
      ctx.fillRect(33, -12, 28, 24);
      ctx.strokeStyle = 'rgba(180,210,255,0.6)';
      ctx.lineWidth = 0.8;
      ctx.strokeRect(33, -12, 28, 24);
      ctx.beginPath();
      for (let i = 1; i < 4; i++) { ctx.moveTo(33 + i * 7, -12); ctx.lineTo(33 + i * 7, 12); }
      ctx.moveTo(33, 0);
      ctx.lineTo(61, 0);
      ctx.stroke();
      ctx.restore();
    }
    const hull = ctx.createRadialGradient(-8, -8, 4, 0, 0, 26);
    hull.addColorStop(0, '#ffffff');
    hull.addColorStop(0.6, '#c7cfee');
    hull.addColorStop(1, '#6f7bb0');
    ctx.fillStyle = hull;
    ctx.beginPath();
    ctx.arc(0, 0, 22, 0, Math.PI * 2);
    ctx.fill();
    ctx.strokeStyle = '#5ef2ff';
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.arc(0, 0, 27, 0, Math.PI * 2);
    ctx.stroke();
    ctx.fillStyle = '#0b1a3a';
    ctx.beginPath();
    ctx.arc(0, 0, 8.5, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = 'rgba(94,242,255,0.85)';
    ctx.beginPath();
    ctx.arc(0, 0, 4 + Math.sin(t * 3), 0, Math.PI * 2);
    ctx.fill();
    for (let i = 0; i < 6; i++) {
      const an = (i * Math.PI) / 3;
      ctx.fillStyle = (Math.floor(t * 2) + i) % 3 === 0 ? '#ffd166' : 'rgba(255,209,102,0.25)';
      ctx.beginPath();
      ctx.arc(Math.cos(an) * 27, Math.sin(an) * 27, 2.2, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.restore();
  }

  drawItems(ctx, t, now) {
    const elapsed = (now - this.itemsAt) / 1000;
    for (const it of this.items) {
      const age = (now - (this.seen.get(it.id) || 0)) / 1000;
      const sc = Math.min(1, 0.2 + age * 3);
      const ttl = it.ttl ? it.ttl - elapsed : 0;
      ctx.save();
      ctx.translate(it.x, it.y + Math.sin(t * 2 + it.id) * 1.5);
      ctx.scale(sc, sc);
      if (it.ttl && ttl < 3) ctx.globalAlpha = Math.sin(now / 70) > 0 ? 1 : 0.35;
      if (it.k === 'dust') this.drawDust(ctx, t, it.id, it.ttl > 0);
      else if (it.k === 'crystal') this.drawCrystal(ctx, t, ttl);
      else this.drawBubble(ctx, t);
      ctx.restore();
    }
  }

  drawDust(ctx, t, id, spilled) {
    const g = ctx.createRadialGradient(0, 0, 0, 0, 0, 11);
    g.addColorStop(0, spilled ? 'rgba(255,200,90,0.5)' : 'rgba(255,230,120,0.55)');
    g.addColorStop(1, 'rgba(255,224,102,0)');
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(0, 0, 11, 0, Math.PI * 2);
    ctx.fill();
    ctx.rotate(t * 0.9 + id);
    ctx.fillStyle = spilled ? '#ffd27a' : '#fff6c8';
    ctx.beginPath();
    for (let i = 0; i < 8; i++) {
      const r = i % 2 ? 2.2 : 7;
      const an = (i * Math.PI) / 4;
      if (i) ctx.lineTo(Math.cos(an) * r, Math.sin(an) * r); else ctx.moveTo(r, 0);
    }
    ctx.closePath();
    ctx.fill();
  }

  drawCrystal(ctx, t, ttl) {
    const g = ctx.createRadialGradient(0, 0, 0, 0, 0, 20);
    g.addColorStop(0, 'rgba(185,140,255,0.6)');
    g.addColorStop(1, 'rgba(185,140,255,0)');
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(0, 0, 20, 0, Math.PI * 2);
    ctx.fill();
    if (ttl > 0) {
      ctx.strokeStyle = 'rgba(185,140,255,0.7)';
      ctx.lineWidth = 1.5;
      ctx.beginPath();
      ctx.arc(0, 0, 15, -Math.PI / 2, -Math.PI / 2 + Math.PI * 2 * clamp(ttl / 14, 0, 1));
      ctx.stroke();
    }
    ctx.rotate(Math.sin(t * 1.5) * 0.25);
    const cg = ctx.createLinearGradient(-8, -11, 8, 11);
    cg.addColorStop(0, '#f1e6ff');
    cg.addColorStop(0.5, '#a77bff');
    cg.addColorStop(1, '#5ef2ff');
    ctx.fillStyle = cg;
    ctx.beginPath();
    ctx.moveTo(0, -11);
    ctx.lineTo(8, 0);
    ctx.lineTo(0, 11);
    ctx.lineTo(-8, 0);
    ctx.closePath();
    ctx.fill();
    ctx.strokeStyle = 'rgba(255,255,255,0.7)';
    ctx.lineWidth = 0.8;
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(-8, 0);
    ctx.lineTo(8, 0);
    ctx.stroke();
  }

  drawBubble(ctx, t) {
    const r = 10 + Math.sin(t * 3) * 0.6;
    const g = ctx.createRadialGradient(-2, -2, 1, 0, 0, r);
    g.addColorStop(0, 'rgba(125,233,255,0.05)');
    g.addColorStop(0.75, 'rgba(125,233,255,0.25)');
    g.addColorStop(1, 'rgba(125,233,255,0.75)');
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(0, 0, r, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = 'rgba(255,255,255,0.8)';
    ctx.beginPath();
    ctx.ellipse(-3.5, -4, 2.6, 1.4, -0.6, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = '#dffbff';
    ctx.font = `700 7px ${FONT}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText('O₂', 0.5, 1.5);
  }

  rock(id, r) {
    let shape = this.rocks.get(id);
    if (!shape) {
      let seed = (id * 9301 + 49297) % 233280;
      const rnd = () => { seed = (seed * 9301 + 49297) % 233280; return seed / 233280; };
      shape = Array.from({ length: 9 }, (_, i) => {
        const an = (i / 9) * Math.PI * 2;
        const rr = 0.76 + rnd() * 0.32;
        return [Math.cos(an) * rr, Math.sin(an) * rr];
      });
      this.rocks.set(id, shape);
    }
    return shape.map(([x, y]) => [x * r, y * r]);
  }

  drawMeteors(ctx, meteors, t) {
    for (const m of meteors) {
      const sp = Math.hypot(m.vx, m.vy) || 1;
      const ux = m.vx / sp;
      const uy = m.vy / sp;
      const L = m.r * 4.5;
      const tg = ctx.createLinearGradient(m.x, m.y, m.x - ux * L, m.y - uy * L);
      tg.addColorStop(0, 'rgba(255,150,70,0.6)');
      tg.addColorStop(1, 'rgba(255,80,40,0)');
      ctx.fillStyle = tg;
      ctx.beginPath();
      ctx.moveTo(m.x + uy * m.r * 0.85, m.y - ux * m.r * 0.85);
      ctx.lineTo(m.x - ux * L, m.y - uy * L);
      ctx.lineTo(m.x - uy * m.r * 0.85, m.y + ux * m.r * 0.85);
      ctx.closePath();
      ctx.fill();
      ctx.save();
      ctx.translate(m.x, m.y);
      ctx.rotate(t * (0.6 + (m.id % 5) * 0.2));
      const rg = ctx.createRadialGradient(-m.r * 0.3, -m.r * 0.3, 1, 0, 0, m.r * 1.1);
      rg.addColorStop(0, '#b6927a');
      rg.addColorStop(1, '#4a3226');
      ctx.fillStyle = rg;
      ctx.beginPath();
      this.rock(m.id, m.r).forEach(([x, y], i) => (i ? ctx.lineTo(x, y) : ctx.moveTo(x, y)));
      ctx.closePath();
      ctx.fill();
      ctx.strokeStyle = 'rgba(255,170,110,0.55)';
      ctx.lineWidth = 1;
      ctx.stroke();
      ctx.fillStyle = 'rgba(40,24,16,0.55)';
      ctx.beginPath();
      ctx.arc(m.r * 0.25, -m.r * 0.2, m.r * 0.22, 0, Math.PI * 2);
      ctx.arc(-m.r * 0.32, m.r * 0.3, m.r * 0.15, 0, Math.PI * 2);
      ctx.fill();
      ctx.restore();
    }
  }

  drawComets(ctx, comets) {
    for (const c of comets) {
      const sp = Math.hypot(c.vx, c.vy) || 1;
      const ux = c.vx / sp;
      const uy = c.vy / sp;
      const L = 95;
      const g = ctx.createLinearGradient(c.x, c.y, c.x - ux * L, c.y - uy * L);
      g.addColorStop(0, 'rgba(255,236,160,0.95)');
      g.addColorStop(1, 'rgba(255,170,60,0)');
      ctx.fillStyle = g;
      ctx.beginPath();
      ctx.moveTo(c.x + uy * 7, c.y - ux * 7);
      ctx.lineTo(c.x - ux * L, c.y - uy * L);
      ctx.lineTo(c.x - uy * 7, c.y + ux * 7);
      ctx.closePath();
      ctx.fill();
      const glow = ctx.createRadialGradient(c.x, c.y, 0, c.x, c.y, 24);
      glow.addColorStop(0, 'rgba(255,220,120,0.75)');
      glow.addColorStop(1, 'rgba(255,220,120,0)');
      ctx.fillStyle = glow;
      ctx.beginPath();
      ctx.arc(c.x, c.y, 24, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = '#fff6d6';
      ctx.beginPath();
      ctx.arc(c.x, c.y, 7, 0, Math.PI * 2);
      ctx.fill();
      if (Math.random() < 0.5) {
        this.parts.push({ x: c.x - ux * 10, y: c.y - uy * 10, vx: -ux * 40 + (Math.random() - 0.5) * 40, vy: -uy * 40 + (Math.random() - 0.5) * 40, life: 0.6, max: 0.6, color: '#ffd166', size: 1.6 });
      }
    }
  }

  // Flèche vers la station quand il faut rentrer (soute pleine ou O₂ bas).
  drawGuide(ctx, players, t) {
    const me = players.find((p) => p.id === this.me);
    if (!me || me.gone || me.docked) return;
    const full = me.cargo.length >= this.start.cargoMax;
    if (!full && me.o2 >= 30) return;
    const s = this.start.station;
    const dx = s.x - me.x;
    const dy = s.y - me.y;
    const d = Math.hypot(dx, dy);
    if (d < s.dock + 10) return;
    const ux = dx / d;
    const uy = dy / d;
    const x = me.x + ux * 38;
    const y = me.y + uy * 38;
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(Math.atan2(uy, ux));
    ctx.globalAlpha = 0.55 + 0.45 * Math.abs(Math.sin(t * 5));
    ctx.fillStyle = me.o2 < 30 ? '#ff5d73' : '#ffd166';
    ctx.beginPath();
    ctx.moveTo(9, 0);
    ctx.lineTo(-5, -6);
    ctx.lineTo(-2, 0);
    ctx.lineTo(-5, 6);
    ctx.closePath();
    ctx.fill();
    ctx.restore();
  }

  // ---- les astronautes : de vrais personnages (casque, visière, combinaison,
  //      bras, jambes, sac à dos et jetpack), pas de simples points.
  drawAstronaut(ctx, p, t, now) {
    const info = this.info.get(p.id);
    if (!info) return;
    const col = COLORS[info.slot % 4];
    const mine = p.id === this.me;
    const sp = Math.hypot(p.vx, p.vy);

    // Orientation : il regarde du côté où il va, et se penche dans le mouvement.
    let face = this.faces.has(p.id) ? this.faces.get(p.id) : (info.slot % 2 ? -1 : 1);
    if (p.vx > 25) face = 1;
    else if (p.vx < -25) face = -1;
    this.faces.set(p.id, face);
    const targetTilt = sp > 20 ? clamp(p.vy / 300, -1, 1) * 0.55 * face : 0;
    const tilt = lerp(this.tilts.get(p.id) || 0, targetTilt, 0.15);
    this.tilts.set(p.id, tilt);
    const rot = p.stun > 0 ? (t * 9) % (Math.PI * 2) : tilt; // étourdi : il tourne sur lui-même
    const bob = Math.sin(t * 2.2 + info.slot * 1.7) * 1.6; // flottement en apesanteur
    const cx = p.x;
    const cy = p.y + bob;

    if (mine) { // repère du joueur local
      ctx.save();
      ctx.strokeStyle = col;
      ctx.globalAlpha = 0.75;
      ctx.lineWidth = 1.3;
      ctx.setLineDash([4, 5]);
      ctx.lineDashOffset = -t * 10;
      ctx.beginPath();
      ctx.arc(cx, cy, 30, 0, Math.PI * 2);
      ctx.stroke();
      ctx.restore();
    }

    // Flamme du jetpack : elle sort de la tuyère du sac à dos, à l'opposé du mouvement.
    const cs = Math.cos(rot);
    const sn = Math.sin(rot);
    const local = (x, y) => [cx + cs * (x * face) - sn * y, cy + sn * (x * face) + cs * y];
    if (p.thrust) {
      const [nx, ny] = local(-10.5, 12);
      let ux = sp > 5 ? -p.vx / sp : -face * 0.4;
      let uy = sp > 5 ? -p.vy / sp : 0.9;
      const ul = Math.hypot(ux, uy) || 1;
      ux /= ul;
      uy /= ul;
      const L = (p.boost ? 30 : 16) + Math.random() * 7;
      const fg = ctx.createLinearGradient(nx, ny, nx + ux * L, ny + uy * L);
      fg.addColorStop(0, p.boost ? 'rgba(220,248,255,0.95)' : 'rgba(255,230,140,0.95)');
      fg.addColorStop(0.45, p.boost ? 'rgba(110,190,255,0.75)' : 'rgba(255,140,50,0.75)');
      fg.addColorStop(1, 'rgba(255,80,40,0)');
      ctx.fillStyle = fg;
      ctx.beginPath();
      ctx.moveTo(nx - uy * 3.6, ny + ux * 3.6);
      ctx.lineTo(nx + ux * L, ny + uy * L);
      ctx.lineTo(nx + uy * 3.6, ny - ux * 3.6);
      ctx.closePath();
      ctx.fill();
      if (Math.random() < (p.boost ? 0.7 : 0.3)) {
        this.parts.push({ x: nx + ux * 6, y: ny + uy * 6, vx: ux * 70 + (Math.random() - 0.5) * 30, vy: uy * 70 + (Math.random() - 0.5) * 30,
          life: 0.35, max: 0.35, color: p.boost ? '#9fd8ff' : '#ffb35c', size: 1.4 });
      }
    }

    ctx.save();
    ctx.translate(cx, cy);
    if (p.inv > 0 && Math.sin(now / 60) > 0) ctx.globalAlpha = 0.4; // invulnérable : clignote
    ctx.rotate(rot);
    ctx.scale(face, 1);
    this.drawAstronautBody(ctx, col, t, info.slot, sp);
    ctx.restore();

    for (let i = 0; i < p.cargo.length; i++) { // la soute : les objets ramassés gravitent autour
      const aa = t * 2.2 + (i * Math.PI * 2) / p.cargo.length;
      const crystal = p.cargo[i] === 'c';
      ctx.fillStyle = crystal ? '#b98cff' : '#ffe066';
      ctx.beginPath();
      ctx.arc(cx + Math.cos(aa) * 27, cy + Math.sin(aa) * 27, crystal ? 3.4 : 2.5, 0, Math.PI * 2);
      ctx.fill();
    }
    if (p.stun > 0) { // petites étoiles d'étourdissement
      ctx.fillStyle = '#ffd166';
      for (let i = 0; i < 3; i++) {
        const aa = t * 6 + (i * Math.PI * 2) / 3;
        ctx.beginPath();
        ctx.arc(cx + Math.cos(aa) * 12, cy - 26 + Math.sin(aa) * 3, 1.9, 0, Math.PI * 2);
        ctx.fill();
      }
    }

    // Jauge d'oxygène et nom au-dessus du casque.
    const o2 = clamp(p.o2 / 100, 0, 1);
    ctx.fillStyle = 'rgba(255,255,255,0.16)';
    roundRectPath(ctx, cx - 13, cy - 34, 26, 3.4, 1.7);
    ctx.fill();
    ctx.fillStyle = p.o2 < 30 ? '#ff5d73' : '#7de9ff';
    if (o2 > 0.02) { roundRectPath(ctx, cx - 13, cy - 34, 26 * o2, 3.4, 1.7); ctx.fill(); }
    const label = info.name + (mine ? ' (toi)' : '');
    ctx.font = `700 11px ${FONT}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'alphabetic';
    ctx.lineJoin = 'round';
    ctx.lineWidth = 3;
    ctx.strokeStyle = 'rgba(2,4,14,0.85)';
    const lw = ctx.measureText(label).width;
    const lx = clamp(cx, lw / 2 + 3, this.W - lw / 2 - 3); // le nom reste dans la zone de jeu
    const ly = Math.max(13, cy - 39);
    ctx.strokeText(label, lx, ly);
    ctx.fillStyle = col;
    ctx.fillText(label, lx, ly);

    const em = this.emotes.get(p.id);
    if (em && now - em.at < 2600) { // bulle de message rapide
      const text = EMOTES[em.id] || '';
      ctx.font = `600 12px ${FONT}`;
      const w = ctx.measureText(text).width + 14;
      const bx = clamp(cx, w / 2 + 3, this.W - w / 2 - 3);
      const y = cy - 62 < 16 ? cy + 44 : cy - 62; // en haut de la carte : la bulle passe dessous
      ctx.globalAlpha = clamp((2600 - (now - em.at)) / 400, 0, 1);
      ctx.fillStyle = 'rgba(10,14,34,0.9)';
      roundRectPath(ctx, bx - w / 2, y - 12, w, 20, 8);
      ctx.fill();
      ctx.strokeStyle = col;
      ctx.lineWidth = 1;
      ctx.stroke();
      ctx.fillStyle = '#fff';
      ctx.fillText(text, bx, y + 2.5);
      ctx.globalAlpha = 1;
    }
  }

  // Le personnage, dessiné de profil (regard vers la droite), centré sur sa
  // zone de collision : casque en haut, jambes en bas.
  drawAstronautBody(ctx, col, t, slot, speed) {
    const swing = Math.sin(t * 2.6 + slot) * 0.22;
    const outline = 'rgba(32,42,86,0.55)';
    // sac à dos + tuyère du jetpack
    ctx.fillStyle = '#8f9ac8';
    roundRectPath(ctx, -15, -6, 8, 17, 3);
    ctx.fill();
    ctx.strokeStyle = outline;
    ctx.lineWidth = 0.9;
    ctx.stroke();
    ctx.fillStyle = '#5b6696';
    ctx.fillRect(-13, 10.5, 5, 2.5);
    ctx.fillStyle = col;
    ctx.fillRect(-13.5, -2, 4.5, 1.6);
    // bras et jambe de l'arrière-plan
    this.limb(ctx, -3, 9, 5.5, 9, 0.2 + swing, '#cdd4f0', col);
    this.limb(ctx, -4, 1, 4.4, 8.5, 0.55 - swing, '#cdd4f0', col);
    // jambe avant
    this.limb(ctx, 3, 9, 5.5, 9, -0.12 - swing, '#eef2ff', col);
    // torse
    const body = ctx.createLinearGradient(-7, -2, 7, 12);
    body.addColorStop(0, '#ffffff');
    body.addColorStop(1, '#bcc5ea');
    ctx.fillStyle = body;
    roundRectPath(ctx, -7.5, -2, 15, 14, 4.5);
    ctx.fill();
    ctx.strokeStyle = outline;
    ctx.stroke();
    ctx.fillStyle = col; // plastron aux couleurs du joueur
    roundRectPath(ctx, -1.5, 1.5, 6.5, 5, 1.5);
    ctx.fill();
    ctx.fillStyle = Math.floor(t * 3 + slot) % 2 ? '#ffffff' : '#ffd166';
    ctx.beginPath();
    ctx.arc(1.7, 4, 1, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = 'rgba(60,70,120,0.45)'; // ceinture
    ctx.fillRect(-7.5, 9, 15, 1.6);
    // bras avant : il tend la main vers l'avant quand il fonce
    this.limb(ctx, 4.5, 1, 4.4, 8.5, speed > 40 ? -1.0 : -0.25 + swing, '#f4f6ff', col);
    // casque
    const helmet = ctx.createRadialGradient(-2, -14, 2, 0, -9, 11);
    helmet.addColorStop(0, '#ffffff');
    helmet.addColorStop(1, '#c3cbee');
    ctx.fillStyle = helmet;
    ctx.beginPath();
    ctx.arc(0, -9, 10, 0, Math.PI * 2);
    ctx.fill();
    ctx.strokeStyle = col;
    ctx.lineWidth = 1.8;
    ctx.stroke();
    // visière teintée à la couleur du joueur, avec un reflet
    const visor = ctx.createLinearGradient(0, -14, 8, -4);
    visor.addColorStop(0, col);
    visor.addColorStop(1, '#141b44');
    ctx.fillStyle = visor;
    ctx.beginPath();
    ctx.ellipse(3.3, -9, 6.2, 5.3, 0, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = 'rgba(255,255,255,0.85)';
    ctx.beginPath();
    ctx.ellipse(1.6, -11.6, 2.2, 1.2, -0.5, 0, Math.PI * 2);
    ctx.fill();
    // antenne avec voyant
    ctx.strokeStyle = '#c3cbee';
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.moveTo(-4.5, -17.5);
    ctx.lineTo(-6.5, -22.5);
    ctx.stroke();
    ctx.fillStyle = Math.sin(t * 4 + slot) > 0 ? col : '#ffffff';
    ctx.beginPath();
    ctx.arc(-6.6, -23, 1.7, 0, Math.PI * 2);
    ctx.fill();
  }

  // Un bras ou une jambe : un segment arrondi + un gant (ou une botte) coloré.
  limb(ctx, x, y, w, len, angle, fill, end) {
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(angle);
    ctx.fillStyle = fill;
    roundRectPath(ctx, -w / 2, 0, w, len, w / 2);
    ctx.fill();
    ctx.strokeStyle = 'rgba(32,42,86,0.45)';
    ctx.lineWidth = 0.8;
    ctx.stroke();
    ctx.fillStyle = end;
    ctx.beginPath();
    ctx.arc(0, len, w * 0.58, 0, Math.PI * 2);
    ctx.fill();
    ctx.restore();
  }

  drawEffects(ctx, dt) {
    for (const q of this.parts) {
      q.life -= dt;
      q.x += q.vx * dt;
      q.y += q.vy * dt;
      q.vx *= 0.95;
      q.vy *= 0.95;
      ctx.globalAlpha = Math.max(0, q.life / q.max);
      ctx.fillStyle = q.color;
      ctx.beginPath();
      ctx.arc(q.x, q.y, q.size, 0, Math.PI * 2);
      ctx.fill();
    }
    this.parts = this.parts.filter((q) => q.life > 0);
    if (this.parts.length > 600) this.parts.splice(0, this.parts.length - 600);
    for (const f of this.floaters) {
      f.life -= dt;
      f.y -= 32 * dt;
      ctx.globalAlpha = clamp(f.life, 0, 1);
      ctx.font = `800 ${Math.round(16 * f.scale)}px ${FONT}`;
      ctx.textAlign = 'center';
      ctx.lineWidth = 3;
      ctx.strokeStyle = 'rgba(2,4,14,0.8)';
      ctx.strokeText(f.text, f.x, f.y);
      ctx.fillStyle = f.color;
      ctx.fillText(f.text, f.x, f.y);
    }
    this.floaters = this.floaters.filter((f) => f.life > 0);
    ctx.globalAlpha = 1;
  }
}

// ---------------------------------------------------------------- ciel étoilé des menus
(function starfield() {
  const c = $('#bg');
  const g = c.getContext('2d');
  let stars = [];
  let dpr = 1;
  function resize() {
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    c.width = Math.round(innerWidth * dpr);
    c.height = Math.round(innerHeight * dpr);
    stars = Array.from({ length: 260 }, () => ({ x: Math.random(), y: Math.random(), z: 0.2 + Math.random() * 0.8, p: Math.random() * 6.3 }));
  }
  function loop(t) {
    if (S.screen !== 'game') {
      const w = c.width;
      const h = c.height;
      const sky = g.createLinearGradient(0, 0, 0, h);
      sky.addColorStop(0, '#060a1c');
      sky.addColorStop(1, '#02030a');
      g.fillStyle = sky;
      g.fillRect(0, 0, w, h);
      for (const [x, y, r, col] of [[0.15, 0.2, 0.45, 'rgba(185,140,255,0.13)'], [0.85, 0.8, 0.5, 'rgba(94,242,255,0.08)'], [0.7, 0.1, 0.3, 'rgba(255,106,213,0.07)']]) {
        const rg = g.createRadialGradient(x * w, y * h, 0, x * w, y * h, r * Math.max(w, h));
        rg.addColorStop(0, col);
        rg.addColorStop(1, 'rgba(0,0,0,0)');
        g.fillStyle = rg;
        g.fillRect(0, 0, w, h);
      }
      for (const s of stars) {
        s.x -= 0.00004 * s.z;
        if (s.x < 0) s.x += 1;
        g.globalAlpha = (0.3 + 0.7 * Math.abs(Math.sin(t / 1000 * s.z * 2 + s.p))) * s.z;
        g.fillStyle = '#e8eeff';
        const r = s.z * 1.6 * dpr;
        g.fillRect(s.x * w, s.y * h, r, r);
      }
      g.globalAlpha = 1;
    }
    requestAnimationFrame(loop);
  }
  window.addEventListener('resize', resize);
  resize();
  requestAnimationFrame(loop);
}());

// ---------------------------------------------------------------- démarrage
connect();
