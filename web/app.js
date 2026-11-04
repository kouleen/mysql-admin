/* MySQL 管理面板前端（原生 JS 单页应用） */
'use strict';

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const state = {
  info: null,
  databases: [],
  tablesByDB: {},          // dbName -> tableInfo[]
  expandedDBs: new Set(),
  currentDB: '',
  currentTable: '',
  columns: [],             // 当前表列元数据
  page: 1,
  pageSize: 50,
  total: 0,
  sort: '',
  order: 'asc',
  editingRow: null,        // null=新增，否则为正在编辑的行数据
  sidebarDefaultDB: '',
  serverCache: null,       // /api/server 最近一次结果，供指标详情弹窗复用
};

/* ---------------- HTTP 封装 ---------------- */

async function api(method, url, body) {
  const opt = { method, headers: {}, credentials: 'same-origin' };
  if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  let resp;
  try {
    resp = await fetch(url, opt);
  } catch (e) {
    throw new Error('无法连接到面板服务: ' + e.message);
  }
  let data = null;
  try { data = await resp.json(); } catch { /* 非 JSON 响应 */ }
  if (resp.status === 401) {
    showLogin();
    throw new Error((data && data.msg) || '会话已失效，请重新连接');
  }
  if (!data) throw new Error('服务端返回了无法解析的响应');
  if (!data.ok) throw new Error(data.msg || '请求失败');
  return data.data;
}

/* ---------------- Toast / 确认框 ---------------- */

function toast(msg, type = 'info', duration = 3200) {
  const el = document.createElement('div');
  el.className = `toast ${type}`;
  el.textContent = msg;
  $('#toasts').appendChild(el);
  setTimeout(() => {
    el.classList.add('hide');
    setTimeout(() => el.remove(), 300);
  }, duration);
}

function confirmDialog(title, message) {
  return new Promise(resolve => {
    $('#confirm-title').textContent = title;
    $('#confirm-message').textContent = message;
    const modal = $('#confirm-modal');
    modal.hidden = false;
    const cleanup = ok => {
      modal.hidden = true;
      okBtn.removeEventListener('click', onOk);
      cancelBtn.removeEventListener('click', onCancel);
      resolve(ok);
    };
    const okBtn = $('#confirm-ok');
    const cancelBtn = $('#confirm-cancel');
    const onOk = () => cleanup(true);
    const onCancel = () => cleanup(false);
    okBtn.addEventListener('click', onOk);
    cancelBtn.addEventListener('click', onCancel);
  });
}

/* ---------------- 工具 ---------------- */

function esc(v) {
  if (v === null || v === undefined) return '';
  return String(v)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

// 按 MySQL 列类型返回 HTML input 类型；非时间类返回空串（用普通 text/textarea）。
function temporalInputType(dataType) {
  const t = String(dataType || '').toLowerCase();
  if (t.includes('datetime') || t === 'timestamp') return 'datetime-local';
  if (t === 'date') return 'date';
  if (t === 'time') return 'time';
  if (t === 'year') return 'number';
  return '';
}

// MySQL 字符串 -> HTML 时间控件 value
//   datetime  "2024-01-15 10:30:00"  -> "2024-01-15T10:30"
//   date      "2024-01-15"            -> "2024-01-15"
//   time      "10:30:00"              -> "10:30"
function toTemporalInputValue(val, dataType) {
  if (val === null || val === undefined || val === '') return '';
  const s = String(val).trim();
  const t = String(dataType || '').toLowerCase();
  if (t.includes('datetime') || t === 'timestamp') {
    const m = s.match(/^(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2})(?::\d{2})?/);
    return m ? `${m[1]}T${m[2]}` : '';
  }
  if (t === 'date') {
    const m = s.match(/^(\d{4}-\d{2}-\d{2})/);
    return m ? m[1] : '';
  }
  if (t === 'time') {
    const m = s.match(/^(\d{2}:\d{2})(?::\d{2})?/);
    return m ? m[1] : '';
  }
  return s;
}

// HTML 时间控件 value -> MySQL 字符串；非时间类原样返回
function fromTemporalInputValue(val, dataType) {
  if (val === null || val === undefined || val === '') return val;
  const t = String(dataType || '').toLowerCase();
  if (t.includes('datetime') || t === 'timestamp') {
    // "2024-01-15T10:30" -> "2024-01-15 10:30:00"
    let s = String(val).replace('T', ' ');
    if (/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/.test(s)) s += ':00';
    return s;
  }
  return val;
}

// 默认值是否是 SQL 表达式（如 CURRENT_TIMESTAMP），这类值不应作为字面量填入表单
function isSQLDefault(def) {
  return typeof def === 'string' && /^[A-Z_]+\(.*\)$/.test(def.trim());
}

// 生成当前时间对应类型的字符串，供"现在"快捷按钮使用
function nowForType(dataType) {
  const d = new Date();
  const pad = n => String(n).padStart(2, '0');
  const t = String(dataType || '').toLowerCase();
  if (t === 'date') return d.toISOString().slice(0, 10);
  if (t === 'time') return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  if (t.includes('datetime') || t === 'timestamp') {
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }
  return '';
}

function toHex(str, limit = 16) {
  let out = '';
  for (let i = 0; i < Math.min(str.length, limit); i++) {
    out += str.charCodeAt(i).toString(16).padStart(2, '0');
  }
  return '0x' + out + (str.length > limit ? '…' : '');
}

function isBinaryType(t) {
  return /blob|binary|varbinary|geometry/.test(t || '');
}

function formatNumber(n) {
  return Number(n || 0).toLocaleString('zh-CN');
}

function formatBytes(v) {
  let n = Number(v || 0);
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

function formatUptime(sec) {
  sec = Number(sec || 0);
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  return d > 0 ? `${d} 天 ${h} 小时` : h > 0 ? `${h} 小时 ${m} 分` : `${m} 分`;
}

/* ---------------- 视图切换 / 登录 ---------------- */

function showLogin() {
  $('#login-view').hidden = false;
  $('#app-view').hidden = true;
}

function showApp() {
  $('#login-view').hidden = true;
  $('#app-view').hidden = false;
}

async function init() {
  try {
    const data = await api('GET', '/api/session');
    enterApp(data.info, data.databases);
  } catch {
    showLogin();
  }
}

function enterApp(info, databases) {
  state.info = info;
  state.databases = databases || [];
  state.sidebarDefaultDB = info.database || '';
  renderConnectionMeta();
  renderDBTree();
  renderQueryDBSelect();
  showApp();
}

function renderConnectionMeta() {
  const i = state.info;
  $('#connection-meta').textContent = `${i.user}@${i.host}:${i.port}${i.database ? ' / ' + i.database : ''} · ${i.version || ''}`;
}

/* ---------------- 侧边栏：数据库树 ---------------- */

async function renderDBTree() {
  const filter = $('#table-filter').value.trim().toLowerCase();
  const tree = $('#db-tree');
  tree.innerHTML = '';

  for (const db of state.databases) {
    const tables = state.tablesByDB[db.name] || [];
    const knownTables = state.tablesByDB[db.name] !== undefined;
    const open = state.expandedDBs.has(db.name);

    const group = document.createElement('div');
    group.className = 'db-group' + (open ? ' open' : '');

    const btn = document.createElement('button');
    btn.className = 'db-name';
    btn.innerHTML = `<span class="arrow">▶</span><span>🗄️ ${esc(db.name)}</span>` +
      (db.system ? '<span class="sys-tag">系统</span>' : '');
    btn.onclick = () => toggleDB(db.name);
    group.appendChild(btn);

    const list = document.createElement('div');
    list.className = 'table-list';
    if (open && knownTables) {
      for (const t of tables) {
        if (filter && !(`${db.name} ${t.name}`.toLowerCase().includes(filter))) continue;
        const tb = document.createElement('button');
        tb.className = 'table-item' +
          (state.currentDB === db.name && state.currentTable === t.name ? ' active' : '');
        tb.innerHTML = `${t.type === 'VIEW' ? '<span class="view-tag">视图</span>' : '📋'}<span>${esc(t.name)}</span>`;
        tb.onclick = () => selectTable(db.name, t.name);
        list.appendChild(tb);
      }
    }
    group.appendChild(list);

    if (filter) {
      // 过滤时自动展开有匹配的库
      if (!knownTables || list.children.length > 0 || db.name.toLowerCase().includes(filter)) {
        if (!knownTables) group.classList.add('open');
      }
      if (!db.name.toLowerCase().includes(filter) && knownTables && list.children.length === 0) {
        continue;
      }
    }
    tree.appendChild(group);
  }

  // 过滤态下，未加载表的库自动拉取一次
  if (filter) {
    for (const db of state.databases) {
      if (db.name.toLowerCase().includes(filter) && state.tablesByDB[db.name] === undefined) {
        loadTables(db.name).then(() => renderDBTree());
      }
    }
  }
}

async function toggleDB(name) {
  if (state.expandedDBs.has(name)) {
    state.expandedDBs.delete(name);
  } else {
    state.expandedDBs.add(name);
    if (state.tablesByDB[name] === undefined) {
      try {
        await loadTables(name);
      } catch (e) {
        state.expandedDBs.delete(name);
        toast(e.message, 'error');
      }
    }
  }
  renderDBTree();
}

async function loadTables(name) {
  const tables = await api('GET', `/api/tables?db=${encodeURIComponent(name)}`);
  state.tablesByDB[name] = tables;
  return tables;
}

// 刷新指定库的表列表缓存。force=false 时仅在已加载过时刷新，避免无谓请求。
async function refreshDBTables(name, force = false) {
  if (!force && state.tablesByDB[name] === undefined) return;
  await loadTables(name);
}

// 全量刷新：重新拉数据库列表，并刷新所有已展开库的表列表。
// 用于在 SQL 控制台执行 DDL（CREATE/DROP/ALTER TABLE 等）后同步左侧树。
async function refreshAll() {
  try {
    const dbs = await api('GET', '/api/databases');
    state.databases = dbs;
    // 并行刷新所有已加载过表的库
    const jobs = Object.keys(state.tablesByDB).map(name =>
      refreshDBTables(name, true).catch(() => { /* 个别库失败不影响整体 */ }));
    await Promise.all(jobs);
    renderQueryDBSelect();
    renderDBTree();
    // 如果当前正在浏览某张表，刷新其数据（表可能被外部改了结构或数据）
    if (state.currentTable) await loadBrowse();
    toast('已刷新库表列表', 'success', 1500);
  } catch (e) {
    toast(e.message, 'error');
  }
}

// 判断 SQL 是否是会改变表结构/库的 DDL，用于决定执行后是否自动刷新侧边栏
function isDDL(sql) {
  const head = sql.replace(/^\s*\/\*[\s\S]*?\*\//, '').trimStart().toLowerCase();
  return /^(create|drop|alter|truncate|rename)\b/.test(head);
}

// 从 SQL 中提取它操作的库名（USE db / db.table 形式），命中则刷新该库表列表
async function refreshAffectedDBs(sql, currentDB) {
  const targets = new Set();
  if (currentDB) targets.add(currentDB);
  // 匹配 db_name.table_name（忽略反引号）
  const re = /`?([a-zA-Z_][\w]*)`?\s*\.\s*`?([a-zA-Z_][\w]*)`?/g;
  let m;
  while ((m = re.exec(sql)) !== null) targets.add(m[1]);
  // 匹配 USE db;
  const useMatch = sql.match(/\buse\s+`?([a-zA-Z_][\w]*)`?/i);
  if (useMatch) targets.add(useMatch[1]);

  for (const db of targets) {
    await refreshDBTables(db, true).catch(() => {});
  }
}

async function selectTable(db, table) {
  state.currentDB = db;
  state.currentTable = table;
  state.page = 1;
  state.sort = '';
  state.order = 'asc';
  renderDBTree();
  switchSubtab('data');
  closeSidebar();
  await loadBrowse();
}

/* ---------------- 数据浏览 ---------------- */

async function loadBrowse() {
  const { currentDB: db, currentTable: table, page, pageSize, sort, order } = state;
  const params = new URLSearchParams({ db, table, page: String(page), pageSize: String(pageSize) });
  if (sort) { params.set('sort', sort); params.set('order', order); }

  const data = await api('GET', '/api/rows?' + params.toString());
  state.columns = data.columns;
  state.total = data.total;
  renderBrowseHead();
  renderTable(data);
  renderPager();
  renderStructure(data.columns); // 列随数据返回，索引在切换到结构页时再取
}

function renderBrowseHead() {
  $('#browse-empty').hidden = true;
  $('#browse-body').hidden = false;
  $('#browse-table-name').textContent = `${state.currentDB} . ${state.currentTable}`;
  $('#browse-table-meta').textContent = `共 ${formatNumber(state.total)} 行`;
}

function typeMap() {
  const m = {};
  for (const c of state.columns) m[c.name] = c;
  return m;
}

function renderTable(data) {
  const types = typeMap();
  const thead = $('#data-thead');
  const tbody = $('#data-tbody');
  thead.innerHTML = '';
  tbody.innerHTML = '';

  const headRow = document.createElement('tr');
  const headers = data.headers || [];
  const rows = data.rows || [];
  for (const h of headers) {
    const th = document.createElement('th');
    th.className = 'sortable';
    const pk = types[h] && types[h].isPK ? '<span class="pk-badge">🔑</span>' : '';
    const arrow = state.sort === h ? (state.order === 'asc' ? ' ▲' : ' ▼') : '';
    th.innerHTML = `${esc(h)}${pk}${arrow}`;
    th.onclick = () => {
      if (state.sort === h) {
        state.order = state.order === 'asc' ? 'desc' : 'asc';
      } else {
        state.sort = h; state.order = 'asc';
      }
      loadBrowse();
    };
    headRow.appendChild(th);
  }
  const actionTh = document.createElement('th');
  actionTh.textContent = '操作';
  headRow.appendChild(actionTh);
  thead.appendChild(headRow);

  if (rows.length === 0) {
    const tr = document.createElement('tr');
    tr.innerHTML = `<td colspan="${headers.length + 1}" style="text-align:center;color:var(--text-dim);padding:28px">暂无数据</td>`;
    tbody.appendChild(tr);
    return;
  }

  for (const row of rows) {
    const tr = document.createElement('tr');
    for (const h of headers) {
      const td = document.createElement('td');
      const v = row[h];
      if (v === null || v === undefined) {
        td.innerHTML = '<span class="cell-null">NULL</span>';
      } else if (isBinaryType(types[h]?.dataType)) {
        td.innerHTML = `<span class="cell-bin" title="${esc(v)}">${esc(toHex(v))}</span>`;
      } else {
        const text = String(v);
        td.innerHTML = `<span class="cell-text" title="${esc(text)}">${esc(text.length > 200 ? text.slice(0, 200) + '…' : text)}</span>`;
      }
      tr.appendChild(td);
    }
    const tdAct = document.createElement('td');
    tdAct.innerHTML = `<div class="row-actions">
      <button class="mini-btn edit">编辑</button>
      <button class="mini-btn del">删除</button>
    </div>`;
    tdAct.querySelector('.edit').onclick = () => openRowModal(row);
    tdAct.querySelector('.del').onclick = () => deleteRow(row);
    tr.appendChild(tdAct);
    tbody.appendChild(tr);
  }
}

function renderPager() {
  const totalPages = Math.max(1, Math.ceil(state.total / state.pageSize));
  $('#page-info').textContent = `第 ${state.page} / ${totalPages} 页 · ${formatNumber(state.total)} 行`;
  $('#page-prev').disabled = state.page <= 1;
  $('#page-next').disabled = state.page >= totalPages;
}

/* ---------------- 行新增 / 编辑 ---------------- */

function openRowModal(row) {
  state.editingRow = row;
  const modal = $('#row-modal');
  const form = $('#row-form');
  form.innerHTML = '';
  $('#row-modal-title').textContent = row ? `编辑行 · ${state.currentTable}` : `新增行 · ${state.currentTable}`;

  for (const c of state.columns) {
    const sqlDef = isSQLDefault(c.default);
    // 新增行：若默认值是 SQL 表达式（CURRENT_TIMESTAMP 等），留空交给 MySQL
    const rawVal = row ? row[c.name]
      : (sqlDef ? '' : (c.default !== null && c.default !== undefined ? c.default : ''));
    const isNull = row ? (row[c.name] === null || row[c.name] === undefined) : false;
    const pkLocked = row && c.isPK;
    const longText = /text|json|blob/.test(c.dataType);
    const temporal = temporalInputType(c.dataType);

    const wrap = document.createElement('div');
    wrap.className = 'form-field';
    const fieldTypeLabel = esc(c.columnType) + (c.isPK ? ' 🔑' : '') + (c.nullable ? '' : ' NOT NULL');

    let fieldHTML;
    if (longText) {
      fieldHTML = `<textarea name="${esc(c.name)}" ${pkLocked ? 'disabled' : ''} placeholder="${esc(c.comment || '')}"></textarea>`;
    } else if (temporal) {
      const v = isNull ? '' : toTemporalInputValue(rawVal, c.dataType);
      fieldHTML = `
        <div class="temporal-row">
          <input name="${esc(c.name)}" type="${temporal}" value="${esc(v)}" ${pkLocked ? 'disabled' : ''} placeholder="${esc(c.comment || '')}" />
          ${!pkLocked ? `<button type="button" class="mini-btn now-btn">现在</button>` : ''}
        </div>`;
    } else {
      fieldHTML = `<input name="${esc(c.name)}" type="text" value="${isNull ? '' : esc(rawVal)}" ${pkLocked ? 'disabled' : ''} placeholder="${esc(c.comment || '')}" />`;
    }

    wrap.innerHTML = `
      <div class="field-head">
        <label style="margin:0">${esc(c.name)}
          <span class="field-type">${fieldTypeLabel}</span>
        </label>
        ${c.nullable && !pkLocked ? `<label class="null-toggle"><input type="checkbox" class="null-cb" ${isNull ? 'checked' : ''}/> NULL</label>` : ''}
      </div>
      ${fieldHTML}`;

    if (longText && !isNull) {
      const ta = wrap.querySelector('textarea');
      ta.value = rawVal ?? '';
    }

    const cb = wrap.querySelector('.null-cb');
    // 用 name 属性精确定位"值输入框"，避免和 NULL 复选框混淆
    const input = wrap.querySelector(`[name="${CSS.escape(c.name)}"]`);
    if (cb && input) cb.onchange = () => { input.disabled = cb.checked; };
    const nowBtn = wrap.querySelector('.now-btn');
    if (nowBtn && input) nowBtn.onclick = () => {
      input.value = nowForType(c.dataType);
      input.dispatchEvent(new Event('input'));
      input.focus();
    };
    if (pkLocked && input) input.title = '主键列不可修改';
    form.appendChild(wrap);
  }
  modal.hidden = false;
}

function collectRowForm() {
  const form = $('#row-form');
  const values = {};
  for (const c of state.columns) {
    const field = form.querySelector(`[name="${CSS.escape(c.name)}"]`);
    if (!field || field.disabled) {
      // 主键(编辑时禁用) 或勾选了 NULL
      const wrap = field?.closest('.form-field');
      const cb = wrap?.querySelector('.null-cb');
      values[c.name] = cb && cb.checked ? null : (field ? fromTemporalInputValue(field.value, c.dataType) : undefined);
      if (!field) values[c.name] = undefined;
      continue;
    }
    const cb = field.closest('.form-field')?.querySelector('.null-cb');
    values[c.name] = cb && cb.checked ? null : fromTemporalInputValue(field.value, c.dataType);
  }
  // 剔除 undefined，避免误写默认列
  for (const k of Object.keys(values)) if (values[k] === undefined) delete values[k];
  return values;
}

async function saveRow() {
  const values = collectRowForm();
  const btn = $('#row-save');
  btn.disabled = true;
  try {
    if (state.editingRow) {
      const pk = {};
      for (const c of state.columns) {
        if (c.isPK) pk[c.name] = state.editingRow[c.name] ?? null;
      }
      for (const k of Object.keys(pk)) if (k in values) delete values[k];
      if (Object.keys(values).length === 0) { toast('没有需要更新的字段', 'info'); return; }
      await api('PUT', '/api/rows', { db: state.currentDB, table: state.currentTable, pk, values });
      toast('已更新', 'success');
    } else {
      // 留空的自增主键交给 MySQL 生成，避免严格模式下类型告警
      for (const c of state.columns) {
        if (/auto_increment/.test(c.extra) && (values[c.name] === '' || values[c.name] === null)) {
          delete values[c.name];
        }
      }
      await api('POST', '/api/rows', { db: state.currentDB, table: state.currentTable, values });
      toast('已插入', 'success');
    }
    $('#row-modal').hidden = true;
    await loadBrowse();
  } catch (e) {
    toast(e.message, 'error', 5000);
  } finally {
    btn.disabled = false;
  }
}

async function deleteRow(row) {
  const pks = state.columns.filter(c => c.isPK);
  const pkDesc = pks.map(c => `${c.name}=${row[c.name] ?? 'NULL'}`).join(', ');
  const okFlag = await confirmDialog('删除确认', `确定删除该行吗？（${esc(pkDesc)}）此操作不可撤销。`);
  if (!okFlag) return;
  const pk = {};
  for (const c of pks) pk[c.name] = row[c.name] ?? null;
  try {
    await api('DELETE', '/api/rows', { db: state.currentDB, table: state.currentTable, pk });
    toast('已删除', 'success');
    await loadBrowse();
  } catch (e) {
    toast(e.message, 'error', 5000);
  }
}

/* ---------------- 表结构 ---------------- */

let structureLoaded = false;

function renderStructure(columns) {
  structureLoaded = false;
  const colsBody = $('#cols-tbody');
  colsBody.innerHTML = '';
  for (const c of columns) {
    const tr = document.createElement('tr');
    tr.innerHTML = `
      <td><strong>${esc(c.name)}</strong>${c.isPK ? ' <span class="pk-badge">🔑</span>' : ''}</td>
      <td class="mono">${esc(c.columnType)}</td>
      <td class="${c.nullable ? 'tag-yes' : 'tag-no'}">${c.nullable ? '是' : '否'}</td>
      <td>${c.isPK ? 'PRI' : ''}</td>
      <td class="mono">${c.default === null || c.default === undefined ? '<span class="cell-null">NULL</span>' : esc(c.default)}</td>
      <td class="mono">${esc(c.extra)}</td>
      <td>${esc(c.comment || '')}</td>`;
    colsBody.appendChild(tr);
  }
  $('#indexes-tbody').innerHTML = '<tr><td colspan="3" style="color:var(--text-dim)">切换到此页时加载…</td></tr>';
}

async function loadStructure() {
  if (structureLoaded) return;
  const data = await api('GET',
    `/api/columns?db=${encodeURIComponent(state.currentDB)}&table=${encodeURIComponent(state.currentTable)}`);
  const body = $('#indexes-tbody');
  body.innerHTML = '';
  if (!data.indexes.length) {
    body.innerHTML = '<tr><td colspan="3" style="color:var(--text-dim)">该表没有索引（主键除外已隐式创建）</td></tr>';
  }
  for (const ix of data.indexes) {
    const tr = document.createElement('tr');
    tr.innerHTML = `
      <td><strong>${esc(ix.name)}</strong></td>
      <td class="${ix.unique ? 'tag-yes' : 'tag-no'}">${ix.unique ? '唯一' : '普通'}</td>
      <td class="mono">${ix.columns.map(esc).join(', ')}</td>`;
    body.appendChild(tr);
  }
  structureLoaded = true;
}

function switchSubtab(name) {
  $$('.subtab').forEach(b => b.classList.toggle('active', b.dataset.subtab === name));
  $('#subtab-data').hidden = name !== 'data';
  $('#subtab-structure').hidden = name !== 'structure';
  if (name === 'structure' && state.currentTable) {
    loadStructure().catch(e => toast(e.message, 'error'));
  }
}

/* ---------------- SQL 控制台 ---------------- */

function renderQueryDBSelect() {
  const sel = $('#query-db');
  sel.innerHTML = '';
  for (const db of state.databases) {
    const opt = document.createElement('option');
    opt.value = db.name;
    opt.textContent = db.name + (db.system ? '（系统）' : '');
    sel.appendChild(opt);
  }
  if (state.sidebarDefaultDB) sel.value = state.sidebarDefaultDB;
}

async function runQuery() {
  const sql = $('#query-sql').value.trim();
  if (!sql) { toast('请输入 SQL 语句', 'info'); return; }
  const btn = $('#query-run');
  btn.disabled = true;
  const started = performance.now();
  const selectedDB = $('#query-db').value;
  try {
    const data = await api('POST', '/api/query', { db: selectedDB, sql });
    renderQueryResult(data, performance.now() - started);
    // 执行成功后，如果是 DDL（建表/改表/删表等），自动刷新受影响库的表列表
    if (data.ok !== false && isDDL(sql)) {
      await refreshAffectedDBs(sql, selectedDB);
      renderDBTree();
      // 如果当前正浏览受影响库里的某张表，也刷新其数据
      if (state.currentTable && (selectedDB === state.currentDB ||
          new RegExp(`\\b${state.currentDB}\\b`).test(sql))) {
        await loadBrowse().catch(() => {});
      }
    }
  } catch (e) {
    $('#query-result').innerHTML =
      `<div class="result-meta"><span class="warn">✗ ${esc(e.message)}</span></div>`;
  } finally {
    btn.disabled = false;
  }
}

function renderQueryResult(data, ms) {
  const box = $('#query-result');
  if (data.type === 'exec') {
    box.innerHTML = `
      <div class="table-wrap glass">
        <div style="padding:18px">
          <p class="result-meta"><span class="ok">✓ 执行成功</span> · 影响行数 ${formatNumber(data.affected)}
            ${data.lastInsertId ? ' · 自增 ID ' + esc(data.lastInsertId) : ''} · 耗时 ${ms.toFixed(0)} ms</p>
        </div>
      </div>`;
    // 写操作后刷新当前浏览数据与表行数
    if (state.currentTable) loadBrowse().catch(() => {});
    return;
  }
  const headers = data.headers || [];
  const rows = data.rows || [];
  const head = headers.map(h => `<th>${esc(h)}</th>`).join('');
  const body = rows.map(r => '<tr>' + headers.map(h => {
    const v = r[h];
    return `<td>${v === null || v === undefined
      ? '<span class="cell-null">NULL</span>'
      : `<span class="cell-text">${esc(String(v).length > 200 ? String(v).slice(0, 200) + '…' : v)}</span>`}</td>`;
  }).join('') + '</tr>').join('');
  box.innerHTML = `
    <p class="result-meta">
      <span class="ok">✓ 返回 ${formatNumber(data.rowCount)} 行</span> · 耗时 ${ms.toFixed(0)} ms
      ${data.truncated ? ' · <span class="warn">结果超过 1000 行，已截断</span>' : ''}
    </p>
    <div class="table-wrap glass">
      <table class="data-table">
        <thead><tr>${head}</tr></thead>
        <tbody>${body || '<tr><td colspan="' + headers.length + '" style="text-align:center;color:var(--text-dim);padding:24px">空结果集</td></tr>'}</tbody>
      </table>
    </div>`;
}

/* ---------------- 服务器状态 ---------------- */

async function loadServerStatus() {
  try {
    const d = await api('GET', '/api/server');
    state.serverCache = d;
    renderServerCards();
    renderServerVars();
  } catch (e) {
    toast(e.message, 'error');
  }
}

// status 中某些细分变量在旧版本 MySQL 上可能不存在，缺失按 0 展示
function sNum(key) {
  const v = state.serverCache?.status?.[key];
  return v === undefined || v === null || v === '' ? '0' : v;
}

function renderServerCards() {
  const d = state.serverCache;
  if (!d) return;
  const s = d.status, v = d.variables;
  // [标签, 值, 样式, 点击动作]
  const cards = [
    ['运行时间', formatUptime(s.uptime)],
    ['当前连接 / 活动线程', `${s.threadsConnected} / ${s.threadsRunning}`, '', 'process'],
    ['最大连接数', formatNumber(v.maxConnections), '', 'maxConn'],
    ['累计连接', formatNumber(s.connections), '', 'connections'],
    ['累计查询', formatNumber(s.questions), '', 'questions'],
    ['慢查询', formatNumber(s.slowQueries), Number(s.slowQueries) > 0 ? 'warn' : '', 'slow'],
    ['失败连接', formatNumber(s.abortedConnects), Number(s.abortedConnects) > 0 ? 'warn' : '', 'aborted'],
    ['接收流量', formatBytes(s.bytesReceived), '', 'traffic'],
    ['发送流量', formatBytes(s.bytesSent), '', 'traffic'],
    ['进程数 / 活动查询', `${d.processes} / ${d.activeQuery}`, '', 'process'],
  ];
  $('#server-cards').innerHTML = cards.map(([label, val, extra, action]) => `
    <div class="metric glass${action ? ' metric-clickable' : ''}" ${action ? `data-action="${action}" title="点击查看详情"` : ''}>
      <div class="label">${label}${action ? ' <span class="metric-more">详情 ›</span>' : ''}</div>
      <div class="value ${extra === 'warn' ? '' : 'small'}">${esc(val)}</div>
    </div>`).join('');
}

function renderServerVars() {
  const v = state.serverCache.variables;
  const rows = [
    ['版本', v.version], ['版本说明', v.versionComment],
    ['字符集 / 排序规则', `${v.charset} / ${v.collation}`],
    ['wait_timeout / interactive_timeout', `${v.waitTimeout}s / ${v.interactiveTimeout}s`],
    ['端口', v.port], ['数据目录', v.dataDir],
  ];
  $('#server-vars-tbody').innerHTML = rows.map(([k, val]) =>
    `<tr><td style="color:var(--text-dim);white-space:nowrap">${k}</td><td class="mono">${esc(val || '-')}</td></tr>`).join('');
}

function formatDuration(sec) {
  if (sec === null || sec === undefined || isNaN(sec)) return '-';
  if (sec < 1) return Math.round(sec * 1000) + ' ms';
  if (sec < 60) return sec.toFixed(2) + ' s';
  const m = Math.floor(sec / 60);
  return m + ' m ' + Math.round(sec % 60) + ' s';
}

/* ---------------- 新建数据库 ---------------- */

function openNewDBModal() {
  $('#newdb-name').value = '';
  $('#newdb-charset').value = '';
  $('#newdb-collation').value = '';
  $('#newdb-modal').hidden = false;
  setTimeout(() => $('#newdb-name').focus(), 50);
}

async function submitNewDB() {
  const name = $('#newdb-name').value.trim();
  if (!name) { toast('请输入数据库名', 'info'); return; }
  const charset = $('#newdb-charset').value;
  const collation = $('#newdb-collation').value;
  const btn = $('#newdb-ok');
  btn.disabled = true;
  try {
    await api('POST', '/api/databases', { name, charset, collation });
    $('#newdb-modal').hidden = true;
    toast(`数据库 ${name} 创建成功`, 'success');
    const dbs = await api('GET', '/api/databases');
    state.databases = dbs;
    renderDBTree();
  } catch (e) {
    toast(e.message, 'error');
  } finally {
    btn.disabled = false;
  }
}

async function openSlowModal() {
  const modal = $('#slow-modal');
  const tbody = $('#slow-tbody');
  const source = $('#slow-source');
  modal.hidden = false;
  source.innerHTML = '<span class="warn">加载中…</span>';
  tbody.innerHTML = '';
  try {
    const d = await api('GET', '/api/slow-queries');
    const items = d.items || [];
    if (items.length === 0) {
      source.textContent = d.source === 'slow_log'
        ? 'slow_log 表暂无记录（仅展示最近 20 条原始慢查询）'
        : '近期没有收集到慢查询摘要（performance_schema 重启或截断后会清空）';
      tbody.innerHTML = '<tr><td colspan="8" style="text-align:center;color:var(--text-3);padding:28px">暂无数据</td></tr>';
      return;
    }
    source.innerHTML = d.source === 'slow_log'
      ? '数据来源：<strong>mysql.slow_log</strong>（原始记录，未聚合，需 log_output=TABLE）'
      : '数据来源：<strong>performance_schema.events_statements_summary_by_digest</strong>（按平均耗时倒序）';
    tbody.innerHTML = items.map((it, i) => {
      const sql = it.sql || '(空)';
      const slow = it.avgSec >= 1 ? 'style="color:var(--danger);font-weight:600"' : '';
      return `<tr>
        <td>${i + 1}</td>
        <td><span class="cell-text" title="${esc(sql)}">${esc(sql.length > 160 ? sql.slice(0, 160) + '…' : sql)}</span></td>
        <td>${esc(it.schema || '-')}</td>
        <td>${formatNumber(it.count)}</td>
        <td ${slow}>${formatDuration(it.avgSec)}</td>
        <td>${formatDuration(it.maxSec)}</td>
        <td>${formatNumber(it.examined)} <small style="color:var(--text-3)">/ 返 ${formatNumber(it.sent)}</small></td>
        <td class="mono" style="white-space:nowrap">${esc(it.lastSeen || '-')}</td>
      </tr>`;
    }).join('');
  } catch (e) {
    source.innerHTML = `<span class="warn">✗ ${esc(e.message)}</span>`;
  }
}

/* ---------------- 指标详情弹窗（键值明细） ---------------- */

// 各卡片对应的明细定义：[status key, 显示名, 说明]
const metricDetails = {
  maxConn: () => {
    const s = state.serverCache.status, v = state.serverCache.variables;
    const max = Number(v.maxConnections || 0);
    const used = Number(s.maxUsedConnections || 0);
    const pct = max > 0 ? (used / max * 100).toFixed(1) : '-';
    return {
      title: '连接容量',
      rows: [
        ['max_connections', formatNumber(v.maxConnections), '允许的最大并发连接数'],
        ['Max_used_connections', formatNumber(s.maxUsedConnections), '历史峰值连接数'],
        ['Threads_connected', formatNumber(s.threadsConnected), '当前打开的连接数'],
        ['峰值使用率', pct + '%', '历史峰值 / 最大连接数'],
      ],
    };
  },
  connections: () => {
    const s = state.serverCache.status;
    return {
      title: '累计连接',
      rows: [
        ['Connections', formatNumber(s.connections), '累计尝试连接数（含失败）'],
        ['Threads_created', formatNumber(s.threadsCreated), '为处理连接创建的线程数'],
        ['Threads_connected', formatNumber(s.threadsConnected), '当前打开的连接数'],
        ['Aborted_connects', formatNumber(s.abortedConnects), '握手阶段失败的连接数'],
        ['Aborted_clients', formatNumber(s.abortedClients), '客户端未正常关闭的连接数'],
      ],
    };
  },
  questions: () => {
    const s = state.serverCache.status;
    return {
      title: '查询统计',
      rows: [
        ['Questions', formatNumber(s.questions), '服务器累计执行的语句总数'],
        ['Com_select', formatNumber(s.comSelect), 'SELECT 查询次数'],
        ['Com_insert', formatNumber(s.comInsert), 'INSERT 次数'],
        ['Com_update', formatNumber(s.comUpdate), 'UPDATE 次数'],
        ['Com_delete', formatNumber(s.comDelete), 'DELETE 次数'],
        ['Com_replace', formatNumber(s.comReplace), 'REPLACE 次数'],
        ['Com_commit', formatNumber(s.comCommit), '事务提交次数'],
        ['Com_rollback', formatNumber(s.comRollback), '事务回滚次数'],
      ],
    };
  },
  aborted: () => {
    const s = state.serverCache.status;
    return {
      title: '失败连接明细',
      rows: [
        ['Aborted_connects', formatNumber(s.abortedConnects), '连接握手失败（密码错误、网络中断、权限不足等）'],
        ['Aborted_clients', formatNumber(s.abortedClients), '客户端未正确关闭连接即退出'],
        ['Connection_errors_max_connections', formatNumber(s.connErrMaxConnections), '因连接数达上限被拒绝'],
        ['Connection_errors_internal', formatNumber(s.connErrInternal), '服务器内部错误'],
        ['Connection_errors_accept', formatNumber(s.connErrAccept), 'accept() 系统调用失败'],
        ['Connection_errors_select', formatNumber(s.connErrSelect), 'select()/poll() 监听失败'],
        ['Connection_errors_peer_address', formatNumber(s.connErrPeerAddress), '客户端地址解析失败'],
        ['Connection_errors_tcpwrap', formatNumber(s.connErrTcpwrap), '被 libwrap/TCP Wrapper 拒绝'],
      ],
    };
  },
  traffic: () => {
    const s = state.serverCache.status;
    const recv = Number(s.bytesReceived || 0), sent = Number(s.bytesSent || 0);
    return {
      title: '网络流量（累计）',
      rows: [
        ['Bytes_received', formatBytes(s.bytesReceived), '累计接收字节'],
        ['Bytes_sent', formatBytes(s.bytesSent), '累计发送字节'],
        ['合计', formatBytes(recv + sent), '接收 + 发送'],
      ],
    };
  },
};

function openMetricModal(action) {
  const builder = metricDetails[action];
  if (!builder || !state.serverCache) return;
  const { title, rows } = builder();
  $('#metric-modal-title').textContent = title;
  $('#metric-tbody').innerHTML = rows.map(([name, value, hint]) => `
    <tr>
      <td class="mono">${esc(name)}</td>
      <td><strong>${esc(value)}</strong></td>
      <td style="color:var(--text-3);font-size:12px">${esc(hint)}</td>
    </tr>`).join('');
  $('#metric-modal').hidden = false;
}

/* ---------------- 进程列表弹窗 ---------------- */

function formatProcTime(sec) {
  sec = Number(sec) || 0;
  if (sec < 60) return sec + ' s';
  const m = Math.floor(sec / 60);
  if (m < 60) return m + ' m ' + (sec % 60) + ' s';
  const h = Math.floor(m / 60);
  return h + ' h ' + (m % 60) + ' m';
}

async function openProcessModal() {
  $('#process-modal').hidden = false;
  await loadProcessList();
}

async function loadProcessList() {
  const tbody = $('#process-tbody');
  const summary = $('#process-summary');
  summary.innerHTML = '<span style="color:var(--text-3)">加载中…</span>';
  tbody.innerHTML = '';
  try {
    const d = await api('GET', '/api/processlist');
    const items = d.items || [];
    const running = items.filter(p => p.command === 'Query' && p.info).length;
    summary.innerHTML = `共 <strong>${items.length}</strong> 个连接，活动查询 <strong>${running}</strong> 个（按 ID 升序）`;
    if (items.length === 0) {
      tbody.innerHTML = '<tr><td colspan="8" style="text-align:center;color:var(--text-3);padding:24px">暂无进程</td></tr>';
      return;
    }
    tbody.innerHTML = items.map(p => {
      const active = p.command === 'Query' && p.info;
      const info = p.info
        ? `<span class="cell-text" title="${esc(p.info)}">${esc(p.info.length > 120 ? p.info.slice(0, 120) + '…' : p.info)}</span>`
        : '<span class="cell-null">—</span>';
      return `<tr${active ? ' style="background:var(--primary-soft)"' : ''}>
        <td class="mono">${p.id}</td>
        <td>${esc(p.user)}</td>
        <td class="mono" style="font-size:12px">${esc(p.host)}</td>
        <td>${esc(p.db || '-')}</td>
        <td>${active ? `<strong style="color:var(--primary)">${esc(p.command)}</strong>` : esc(p.command)}</td>
        <td class="mono" style="white-space:nowrap">${formatProcTime(p.timeSec)}</td>
        <td style="font-size:12px">${esc(p.state || '-')}</td>
        <td>${info}</td>
      </tr>`;
    }).join('');
  } catch (e) {
    summary.innerHTML = `<span class="warn">✗ ${esc(e.message)}</span>`;
  }
}

/* ---------------- 侧边栏（移动端抽屉） ---------------- */

function openSidebar() {
  $('#sidebar').classList.add('open');
  $('#sidebar-mask').classList.add('show');
}
function closeSidebar() {
  $('#sidebar').classList.remove('open');
  $('#sidebar-mask').classList.remove('show');
}

/* ---------------- 事件绑定 ---------------- */

function bindEvents() {
  $('#login-form').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const btn = $('#login-btn');
    btn.disabled = true;
    btn.classList.add('loading');
    btn.innerHTML = '<span class="spinner"></span><span class="btn-label">连接中…</span>';
    try {
      const data = await api('POST', '/api/session', {
        host: fd.get('host'), port: fd.get('port'), user: fd.get('user'),
        password: fd.get('password'), database: fd.get('database'),
      });
      enterApp(data.info, data.databases);
      toast('连接成功', 'success');
    } catch (err) {
      toast(err.message, 'error', 5000);
    } finally {
      btn.disabled = false;
      btn.classList.remove('loading');
      btn.innerHTML = '<span class="spinner"></span><span class="btn-label">连接</span>';
    }
  });

  $('#logout-btn').addEventListener('click', async () => {
    const okFlag = await confirmDialog('断开连接', '确定断开当前 MySQL 连接吗？');
    if (!okFlag) return;
    try { await api('DELETE', '/api/session'); } catch { /* 忽略 */ }
    showLogin();
    toast('已断开连接', 'info');
  });

  $('#sidebar-toggle').addEventListener('click', openSidebar);
  $('#sidebar-mask').addEventListener('click', closeSidebar);
  $('#sidebar-refresh').addEventListener('click', () => refreshAll());
  $('#db-new').addEventListener('click', openNewDBModal);
  $('#newdb-cancel').addEventListener('click', () => { $('#newdb-modal').hidden = true; });
  $('#newdb-ok').addEventListener('click', submitNewDB);
  $('#newdb-name').addEventListener('keydown', e => { if (e.key === 'Enter') submitNewDB(); });
  $('#newdb-modal').addEventListener('click', e => {
    if (e.target.id === 'newdb-modal') $('#newdb-modal').hidden = true;
  });

  // 指标卡片点击（事件委托，卡片为动态渲染）：按 data-action 分发
  $('#server-cards').addEventListener('click', e => {
    const card = e.target.closest('[data-action]');
    if (!card) return;
    const action = card.dataset.action;
    if (action === 'slow') openSlowModal();
    else if (action === 'process') openProcessModal();
    else openMetricModal(action);
  });

  // 通用指标弹窗关闭
  $$('#metric-modal [data-metric-close]').forEach(b =>
    b.addEventListener('click', () => { $('#metric-modal').hidden = true; }));
  $('#metric-modal').addEventListener('click', e => {
    if (e.target.id === 'metric-modal') $('#metric-modal').hidden = true;
  });

  // 进程弹窗
  $('#process-refresh').addEventListener('click', () => loadProcessList());
  $$('#process-modal [data-process-close]').forEach(b =>
    b.addEventListener('click', () => { $('#process-modal').hidden = true; }));
  $('#process-modal').addEventListener('click', e => {
    if (e.target.id === 'process-modal') $('#process-modal').hidden = true;
  });

  $('#slow-close').addEventListener('click', () => { $('#slow-modal').hidden = true; });
  $('#slow-modal').addEventListener('click', e => {
    if (e.target.id === 'slow-modal') $('#slow-modal').hidden = true;
  });

  $('#table-filter').addEventListener('input', () => {
    // 输入过滤词时展开全部库并懒加载表
    const val = $('#table-filter').value.trim();
    if (val) {
      for (const db of state.databases) {
        state.expandedDBs.add(db.name);
        if (state.tablesByDB[db.name] === undefined) {
          loadTables(db.name).then(() => renderDBTree()).catch(() => {});
        }
      }
    }
    renderDBTree();
  });

  $$('.tab').forEach(t => t.addEventListener('click', () => {
    $$('.tab').forEach(x => x.classList.toggle('active', x === t));
    const name = t.dataset.tab;
    $('#tab-browse').hidden = name !== 'browse';
    $('#tab-query').hidden = name !== 'query';
    $('#tab-server').hidden = name !== 'server';
    if (name === 'server') loadServerStatus();
  }));

  $$('.subtab').forEach(b => b.addEventListener('click', () => switchSubtab(b.dataset.subtab)));

  $('#page-prev').addEventListener('click', () => { if (state.page > 1) { state.page--; loadBrowse(); } });
  $('#page-next').addEventListener('click', () => {
    const totalPages = Math.max(1, Math.ceil(state.total / state.pageSize));
    if (state.page < totalPages) { state.page++; loadBrowse(); }
  });
  $('#page-size').addEventListener('change', e => {
    state.pageSize = Number(e.target.value); state.page = 1;
    if (state.currentTable) loadBrowse();
  });

  $('#btn-refresh').addEventListener('click', async () => {
    // 刷新数据同时重新拉取当前库的表列表（应对外部改了表结构的情况）
    try {
      if (state.currentDB) await refreshDBTables(state.currentDB, true);
      renderDBTree();
      await loadBrowse();
    } catch (e) { toast(e.message, 'error'); }
  });
  $('#btn-add').addEventListener('click', () => openRowModal(null));
  $('#btn-truncate').addEventListener('click', async () => {
    const okFlag = await confirmDialog('清空表', `警告：TRUNCATE 将永久删除表「${esc(state.currentTable)}」中的全部数据，且不可回滚，确定继续吗？`);
    if (!okFlag) return;
    try {
      await api('POST', '/api/truncate', { db: state.currentDB, table: state.currentTable });
      toast('表已清空', 'success');
      await loadBrowse();
    } catch (e) { toast(e.message, 'error', 5000); }
  });

  $('#row-save').addEventListener('click', saveRow);
  $$('#row-modal [data-close-modal]').forEach(b =>
    b.addEventListener('click', () => { $('#row-modal').hidden = true; }));
  $('#row-modal').addEventListener('click', e => {
    if (e.target.id === 'row-modal') $('#row-modal').hidden = true;
  });
  $('#confirm-modal').addEventListener('click', e => {
    if (e.target.id === 'confirm-modal') $('#confirm-cancel').click();
  });

  $('#query-run').addEventListener('click', runQuery);
  $('#query-sql').addEventListener('keydown', e => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); runQuery(); }
  });
}

bindEvents();
init();
