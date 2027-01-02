'use strict';
// Draws what haven_core reports. Every text from Python goes through esc() and nothing is decided here.
const $ = (s, r = document) => r.querySelector(s);
const esc = v => String(v ?? '').replace(/[&<>"']/g, c => `&#${c.charCodeAt(0)};`);
const call = (name, ...a) => window.pywebview.api[name](...a);
const icon = k => `<svg class="ic"><use href="#i-${k}"/></svg>`;
const logo = s => `<svg width="${s}" height="${s}" aria-hidden="true"><use href="#logo"/></svg>`;
const clock = at => new Date(at * 1000).toTimeString().slice(0, 5);
const PAGES = { home: ['home', '总览'], sos: ['sos', '断网急救'], guard: ['shield', '防护'], backup: ['box', '备份'], more: ['gear', '设置'] };
const MARKS = { ok: 'M5 10.5l3.5 3.5L15 7', add: 'M10 5v10M5 10h10', self: 'M10 5v6M10 14.5v.5', warn: 'M10 5v6M10 14.5v.5' };
const mark = s => `<i class="mark ${s}"><svg viewBox="0 0 20 20"><path d="${MARKS[s] || MARKS.warn}"/></svg></i>`;

let me = {}, page = 'home', seen = null, checking = false, working = '', log = '', copies = {};

function toast(text) {
  if (!text) return;
  const box = $('#toast');
  box.textContent = text;
  box.classList.add('on');
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => box.classList.remove('on'), 4000 + text.length * 90);
}

function ask(title, text, yes) {
  const box = $('#ask');
  $('h3', box).textContent = title;
  $('p', box).textContent = text;
  const [go, no] = box.querySelectorAll('button');
  go.textContent = yes;
  box.showModal();
  no.focus();
  return new Promise(done => {
    go.onclick = () => box.close('yes');
    no.onclick = () => box.close('no');
    box.oncancel = () => { box.returnValue = 'no'; };
    box.onclose = () => done(box.returnValue === 'yes');
  });
}

// --- The line from this computer to the site ---

function scene(stops) {
  const at = Object.fromEntries(stops.map(s => [s.name, s]));
  const b = '#4a2f23', o = '#db6a42';
  const part = (x1, x2, to) => {
    const m = (x1 + x2) / 2;
    if (to.state === 'bad') return `<path d="M${x1} 128H${m - 20}M${m + 20} 128H${x2}" stroke="${o}" stroke-width="9"/><path d="M${m - 11} 108l22 40M${m + 11} 108l-22 40" stroke="${o}" stroke-width="7"/>`;
    if (to.state === 'ok') return `<path d="M${x1} 128H${x2}" stroke="${b}" stroke-width="9"/><circle cx="${m}" cy="128" r="9" fill="${b}"/>`;
    return `<path d="M${x1} 128H${x2}" stroke="#b89a89" stroke-width="7" stroke-dasharray="2 17"/>`;
  };
  const label = (x, name, s) => `<text x="${x}" y="223" class="l1">${name}</text><text x="${x}" y="251" class="l2${s.state === 'bad' ? ' bad' : ''}">${esc(s.note)}</text>`;
  const dim = s => s.state === 'off' ? ' class="dim"' : '';
  const lamp = { ok: '#2f7d5b', bad: o }[at.proxy.state] || '#cdb5a7';
  const words = stops.map((s, i) => ['这台电脑', '代理', '出口', '网站'][i] + s.note).join('，');
  return `<svg class="scene" viewBox="0 0 900 272" role="img" aria-label="${esc(words)}"><rect y="186" width="900" height="86" fill="#f4d9c8"/><path d="M0 186H900" stroke="${b}" stroke-width="6"/>
<g fill="none" stroke-linecap="round">${part(196, 342, at.proxy.state === 'off' && at.exit.state === 'ok' ? at.exit : at.proxy)}${part(446, 568, at.exit)}${part(668, 742, at.site)}</g>
<svg x="44" y="46" width="164" height="164"><use href="#logo"/></svg>
<g${dim(at.proxy)} stroke="${b}" stroke-linejoin="round"><rect x="346" y="70" width="96" height="114" rx="10" fill="#fff" stroke-width="8"/><path d="M368 98h52M368 122h52M368 146h28" stroke-width="7" stroke-linecap="round"/><circle cx="424" cy="146" r="8" fill="${lamp}" stroke="none"/></g>
<g${dim(at.exit)} stroke="${b}" stroke-linejoin="round"><path d="M572 184V92l46-34 46 34v92z" fill="#fff" stroke-width="8"/><path d="M618 184v-40" stroke-width="7"/><circle cx="618" cy="106" r="9" fill="${b}" stroke="none"/></g>
<g${dim(at.site)} stroke="${b}" stroke-linejoin="round"><path d="M746 184V84h58v100zM804 184V44h56v140z" fill="#fff" stroke-width="8"/><path d="M766 108h18M766 132h18M822 72h20M822 98h20M822 124h20" stroke-width="7" stroke-linecap="round"/></g>
${label(126, '这台电脑', at.pc)}${label(394, '代理', at.proxy)}${label(618, '出口', at.exit)}${label(803, '网站', at.site)}</svg>`;
}

const blank = [['pc', '正在看'], ['proxy', '正在看'], ['exit', '正在看'], ['site', '正在看']].map(([name, note]) => ({ name, note, state: 'unknown' }));
const head = (title, text, buttons = '') => `<div class="head"><div><h3>${esc(title)}</h3><p>${esc(text)}</p></div><div class="bt">${buttons}</div></div>`;
const button = (act, text, main = '', arg = '') => `<button data-act="${act}" data-arg="${esc(arg)}"${main && ' class="p"'}${working ? ' disabled' : ''}>${working === act + arg ? '<i class="busy"></i>' : ''}${esc(text)}</button>`;
const again = () => `<button data-act="check" class="p"${checking ? ' disabled' : ''}>${checking ? '<i class="busy"></i>正在检查' : '重新检查'}</button>`;
const tile = (name, t) => `<div><p>${name}</p><b><i class="dot ${t ? t.state : ''}"></i>${esc(t ? t.value : '正在看')}</b><small>${esc(t ? t.note : '')}</small></div>`;
const flip = (act, on, name, off = false) => `<button class="sw" role="switch" aria-label="${name}" aria-checked="${!!on}" data-act="${act}"${off || working ? ' disabled' : ''}></button>`;

const draw = {
  home() {
    const t = seen ? seen.tiles : {};
    const rows = (me.today ? me.today.rows : []).map(r => `<div><time>${clock(r.at)}</time><b>${esc(r.what)}</b><span>${esc(r.note)}</span></div>`).join('');
    const none = !me.today ? '正在读记录' : me.today.complete ? '今天没有记到断线。窗口开着的时候才会记。' : '没有记到断线，但有一部分系统记录读不到。';
    return head(seen ? seen.title : '正在检查', seen ? `${seen.text} ${clock(seen.at)} 查的` : '大约需要十秒', again())
      + scene(seen ? seen.stops : blank)
      + `<div class="tri">${tile('域名查询', t.names)}${tile('真实 IP', t.address)}${tile('断线保护', t.guard)}</div>`
      + `<h4>今天发生过什么</h4><div class="ls">${rows || `<div><span>${none}</span></div>`}</div>`;
  },
  sos() {
    const fine = seen && !seen.broken && seen.stops[3].state === 'ok';
    const own = me.system === 'windows';
    const steps = own ? '<li>请 v2rayN 重启它的网络核心</li><li>等它重新连上</li><li>再查一遍，告诉你好了没有</li>'
      : '<li>打开你的代理软件</li><li>点一次「重启服务」</li><li>回到这里，点重新检查</li>';
    return head(!seen ? '正在检查' : fine ? '现在没有断' : seen.title, seen ? seen.text : '大约需要十秒', own ? button('restart', '一键恢复', 1) : again())
      + scene(seen ? seen.stops : blank)
      + `<div class="two"><div><h4>${own ? '点了会做什么' : '怎么恢复'}</h4><ol>${steps}</ol><p class="sm">${own ? '期间会断网约 15 秒。不换节点，不改设置。只对 v2rayN 有用。' : '这个系统上不能代你点。'}</p></div>`
      + `<div><h4>打开软件后收到的数据</h4>${bars()}</div></div>`
      + `<div class="bt">${own ? button('log', log ? '收起记录' : '查看卡顿前后的记录') : ''}${button('export', '导出给别人看')}</div>`
      + (log ? `<div class="note"><pre>${esc(log)}</pre></div>` : '');
  },
  guard() {
    const t = seen ? seen.tiles : {};
    const open = k => t[k] && ['bad', 'warn'].includes(t[k].state);
    const unsure = ['names', 'six', 'address'].some(k => t[k] && t[k].state === 'unknown');
    const title = !seen ? '正在检查' : open('address') ? `真实 IP ${t.address.value}` : open('names') ? `域名查询${t.names.value}`
      : open('six') ? 'IPv6 没走代理' : unsure ? '有一项没查出来' : '电脑这边没有发现泄漏';
    const g = t.guard && t.guard.state === 'ok', state = me.guard;
    return head(title, '浏览器要单独查，点下面第一格打开检查页。', again())
      + `<div class="tri"><button data-act="leak"><p>浏览器</p><b><i class="dot"></i><span class="link">打开检查页</span></b><small>结果在浏览器里看</small></button>${tile('域名查询', t.names)}${tile('IPv6', t.six)}</div>`
      + `<h4>防护开关</h4><div class="sws">`
      + (me.system === 'windows' ? `<div><div><b>断线保护</b><p>代理一断，就不让电脑直接上网。</p><p class="effect">会影响整台电脑，国内网站的直连也会被拦。换节点前要先暂停。</p></div>${flip('killswitch', g, '断线保护')}</div>` : '')
      + `<div><div><b>掉线提醒</b><p>代理没有回应时，弹一条通知。这个窗口开着时才有用。</p><p class="sm">不改任何设置。</p></div>${flip('remind', me.remind, '掉线提醒')}</div>`
      + `<div><div><b>开机自动检查</b><p>开机联网后查一遍，正常就不打扰。</p><p class="sm">只加一个你自己的开机启动项，随时能关。</p></div>${flip('startup', me.startup, '开机自动检查')}</div></div>`
      + (me.system === 'windows' ? `<div class="note">被断线保护拦住上不了网？<button class="link" data-act="release">点这里立即解除</button></div>` : '');
  },
  backup() {
    const rows = me.backups || [];
    const last = kind => rows.find(r => r.kind === kind);
    const card = (kind, name, text) => `<div><b>${name}</b><p>${text}</p><strong>${last(kind) ? day(last(kind).at, true) : '还没有备份'}</strong><div class="bt">${button('backup', '备份', '', kind)}${last(kind) ? button('restore', kind === 'v2rayn' && me.system === 'windows' ? '还原' : '取出', '', last(kind).id) : ''}</div></div>`;
    const both = last('v2rayn') && last('claude');
    const old = rows.slice(0, 12).map(r => `<div><time>${day(r.at)}</time><b>${r.kind === 'v2rayn' ? 'v2rayN 配置' : 'Claude Code 设置'}</b><span>${r.id in copies ? copies[r.id] ? '核对过，可以用' : '文件对不上，别用这一份' : '正在核对'}</span>${copies[r.id] ? button('restore', r.kind === 'v2rayn' && me.system === 'windows' ? '还原' : '取出', '', r.id) : ''}</div>`).join('');
    return head(!me.backups ? '正在读备份' : both ? '两份都备好了' : rows.length ? '还差一份没备份' : '还没有备份', '只存在这台电脑，不上传', button('backupall', '全部备份', 1))
      + `<div class="cards">${card('v2rayn', 'v2rayN 配置', '节点、订阅和分流规则')}${card('claude', 'Claude Code 设置', '不含聊天记录和项目')}</div>`
      + `<div class="note">备份里有线路口令。别发给别人，也别放进公开仓库。</div>`
      + `<h4>以前的备份</h4><div class="ls">${old || '<div><span>备份之后会列在这里。</span></div>'}</div>`
      + (rows.length ? `<div><button class="link" data-act="open" data-arg="backups">打开备份文件夹</button></div>` : '');
  },
  more() {
    const remove = { windows: '', mac: '退出后，把「应用程序」里的 Claude Haven 拖进废纸篓。', linux: '在系统的软件管理里找到 Claude Haven，点移除。' }[me.system];
    return head('设置', `Claude Haven ${me.version}`)
      + `<div class="sws"><div><div><b>联网检查</b><p>检查时打开一次 example.com，看网站能不能打开。</p><p class="sm">关掉后，出口和网站两段会写“没有查”。</p></div>${flip('online', me.online, '联网检查')}</div>`
      + `<div><div><b>旧版工具</b><p>${me.system === 'windows' ? '整机分流、导出规则、专用账户保护、长时间观察' : '导出规则、诊断报告'}这些还在旧版界面里。</p></div><div class="bt">${button('open', '打开', '', 'classic')}</div></div>`
      + `<div><div><b>再看一遍缺什么</b><p>回到第一次打开时的检查。</p></div><div class="bt">${button('first', '重新检查环境')}</div></div>`
      + `<div><div><b>卸载</b><p>${remove || '先关掉这个窗口再继续。备份会留着。'}</p></div>${me.system === 'windows' ? `<div class="bt">${button('remove', '卸载')}</div>` : ''}</div></div>`;
  },
};

function day(at, hour) {
  const d = new Date(at * 1000), days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / 864e5);
  const name = days === 0 ? '今天' : days === 1 ? '昨天' : `${d.getMonth() + 1} 月 ${d.getDate()} 日`;
  return hour || days < 2 ? `${name} ${clock(at)}` : name;
}

function bars() {
  const rows = (me.now && me.now.bars) || [];
  if (rows.length < 3) return '<p class="sm">刚打开，过一两分钟就有了。</p>';
  // Downloads are thousands of times larger than an idle line, so the height is on a log scale.
  const top = Math.max(...rows.map(r => Math.log10(r.bytes + 1)), 1);
  return `<div class="bars">${rows.map(r => `<i class="${r.bad ? 'bad' : ''}" style="height:${Math.round(Math.log10(r.bytes + 1) / top * 100)}%"></i>`).join('')}</div>`
    + `<div class="axis"><span>${clock(rows[0].at)}</span><span>${me.now.break ? esc(me.now.break) : ''}</span><span>现在</span></div>`;
}

function show() {
  if (me.first) return first();
  const nav = Object.entries(PAGES).map(([k, [i, t]]) => `<button data-page="${k}"${k === page ? ' aria-current="page"' : ''}>${icon(i)}${t}</button>`).join('');
  const top = $('.page')?.scrollTop || 0, focus = document.activeElement?.dataset;
  $('#app').innerHTML = `<nav class="rail"><div class="brand">${logo(46)}Claude Haven</div>${nav}</nav><section class="page">${draw[page]()}</section>`;
  $('.page').scrollTop = top;
  if (focus && (focus.act || focus.page)) {
    $(focus.page ? `[data-page="${focus.page}"]` : `[data-act="${focus.act}"]`)?.focus({ preventScroll: true });
  }
}

// --- The first time ---

function first() {
  const list = me.setup ? me.setup.rows : null;
  const lack = list && me.setup.missing;
  const rows = (list || []).map(r => `<div${r.state === 'add' || r.state === 'self' ? ' class="hi"' : ''}>${mark(r.state)}<b>${esc(r.name)}</b><span>${esc(r.note)}</span>${r.state === 'add' ? `<em class="tag">${working ? '正在安装' : '待安装'}</em>` : ''}${r.page ? `<button data-act="open" data-arg="${r.page}">官方下载页</button>` : ''}</div>`).join('');
  const install = list && me.setup.install.length;
  $('#app').innerHTML = `<section class="first">${logo(210)}<h2>第一次打开，<br>先把环境装好</h2><p>只看这台电脑，不上传。</p></section>
<section class="page"><h3>${!list ? '正在检查' : lack ? `检查完了，还差 ${lack} 样` : '检查完了，都齐了'}</h3><div class="ls">${rows || '<div><span>正在看这台电脑上有什么。</span></div>'}</div>
<div class="note"><b>代理线路要你自己填</b><br>线路在你的代理软件里填。我们不提供线路，也不会看到它。</div>
<div class="choice">${flip('firstonline', me.online, '联网检查')}<span>检查网络时，打开一次 example.com 看看通不通。以后在设置里能改。</span></div>
<div class="bt">${install ? button('install', '全部装好', 1) + button('enter', '跳过，直接进去') : button('enter', '进入主界面', 1)}</div>
<p class="sm">${install ? '中途失败会自动撤回，不留半截。' : ''}</p></section>`;
}

// --- What happens on a press ---

async function look() {
  if (checking) return;
  checking = true;
  show();
  try {
    seen = await call('check');
  } catch { toast('这次没有查完，请再试一次。'); }
  checking = false;
  show();
  me.today = await call('today');
  show();
}

async function work(name, action) {
  if (working) return;
  working = name;
  show();
  let answer = null;
  try { answer = await action(); } catch { answer = { text: '没有完成，请再试一次。' }; }
  working = '';
  show();
  if (answer) toast(answer.text);
  return answer;
}

async function copiesNow() {
  me.backups = await call('backups');
  show();
  for (const r of me.backups.slice(0, 12)) if (!(r.id in copies)) { copies[r.id] = await call('verified', r.id); if (page === 'backup') show(); }
}

const acts = {
  check: look,
  leak: () => call('open', 'leak'),
  open: arg => call('open', arg),
  export: () => work('export', () => call('export')),
  async restart() {
    if (!seen?.broken && !await ask('现在没有查到断线', '还要重启 v2rayN 的网络核心吗？会断网约 15 秒。', '重启')) return;
    const done = await work('restart', async () => {
      const answer = await call('restart');
      if (answer.done) { toast(answer.text + '等 15 秒再查。'); await new Promise(r => setTimeout(r, 15000)); }
      return answer;
    });
    if (done?.done) { await look(); toast(seen.broken ? '还没好。' + seen.text : '好了，' + seen.title + '。'); }
  },
  async log() {
    if (log) { log = ''; return show(); }
    await work('log', async () => { log = await call('log'); });
  },
  async killswitch() {
    const state = seen?.tiles.guard;
    if (!state || state.state === 'unknown') return toast('先等检查完成。');
    if (state.value === '没开') {
      if (await ask('第一次开要先填线路', '断线保护只放行你自己的节点，所以要先填节点的地址和端口。开了以后，代理一断整台电脑都上不了网，国内网站的直连也会被拦。\n\n现在打开设置说明吗？', '打开说明')) call('open', 'killswitch');
      return;
    }
    const on = state.state !== 'ok';
    if (!await ask(on ? '恢复断线保护？' : '暂停断线保护？', on ? '恢复后，代理一断整台电脑都上不了网。Windows 会问你要不要允许。' : '暂停后，代理断开时电脑会直接上网，网站能看到真实 IP。Windows 会问你要不要允许。', on ? '恢复' : '暂停')) return;
    await work('guard', () => call('guard', on));
    look();
  },
  async release() {
    if (!await ask('立即解除断线保护？', '解除后，代理没开时电脑会直接上网，网站能看到真实 IP。Windows 会问你要不要允许。', '解除')) return;
    await work('guard', () => call('guard', false));
    look();
  },
  async remind() { me.remind = await call('remind', !me.remind); show(); },
  async startup() { me.startup = await call('startup', !me.startup); show(); },
  async online() { me.online = await call('online', !me.online); show(); look(); },
  firstonline() { me.online = !me.online; show(); },
  async backup(kind) { await work('backup' + kind, () => call('back_up', kind)); copiesNow(); },
  async backupall() {
    await work('backupall', async () => {
      const a = await call('back_up', 'v2rayn'), b = await call('back_up', 'claude');
      return { text: a.done && b.done ? '两份都备好了，并且核对过。' : [a, b].map(x => x.text).join('') };
    });
    copiesNow();
  },
  async restore(id) {
    const place = me.system === 'windows' && !id.startsWith('claude');
    if (!await ask(place ? '用这份备份换掉现在的配置？' : '把这份备份取出来？', place ? '先从托盘退出 v2rayN。现在的配置会留一份在旁边，不会删。' : '会放进一个新文件夹，现在用的设置不会动。', place ? '还原' : '取出')) return;
    await work('restore' + id, () => call('restore', id));
  },
  async install() {
    if (!await ask('从官方下载 Claude Code？', '会从 claude.ai 下载 Anthropic 的官方安装程序，只装给你这个用户。大约几分钟。登录要你自己来。', '下载并安装')) return;
    await work('install', async () => {
      let text = '';
      for (const name of me.setup.install) text += (await call('install', name)).text;
      me.setup = await call('setup');
      return { text };
    });
  },
  async enter() { await call('enter', me.online); me.first = false; page = 'home'; look(); },
  async first() { me.first = true; me.setup = null; show(); me.setup = await call('setup'); show(); },
  async remove() {
    if (await ask('卸载 Claude Haven？', 'Windows 会问你要不要允许，然后卸载程序会再确认一次。备份会留着。请先关掉这个窗口。', '打开卸载程序')) call('open', 'remove');
  },
};

function go(name) {
  page = name;
  show();
  $('.page').scrollTop = 0;
  if (name === 'backup') copiesNow();
  if (name === 'guard') call('startup').then(on => { me.startup = on; show(); });
}

document.addEventListener('click', e => {
  const to = e.target.closest('[data-page]'), act = e.target.closest('[data-act]');
  if (to) go(to.dataset.page);
  else if (act && !act.disabled) acts[act.dataset.act](act.dataset.arg);
});
document.addEventListener('keydown', e => {
  if (e.ctrlKey && e.key >= '1' && e.key <= '5' && !me.first) go(Object.keys(PAGES)[e.key - 1]);
  if (e.key === 'F5') { e.preventDefault(); if (!me.first) look(); }
});

async function begin() {
  me = await call('start');
  me.first = !me.ready;
  show();
  if (me.first) { me.setup = await call('setup'); show(); } else look();
  setInterval(async () => {
    const before = me.now?.break;
    me.now = await call('now');
    if (me.first) return;
    if (before !== me.now.break) look();  // A break began or ended: read everything again.
    else if (page === 'sos' && !$('#ask').open) show();
  }, 5000);
}
if (window.pywebview?.api?.start) begin(); else window.addEventListener('pywebviewready', begin);
