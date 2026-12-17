const $ = (selector) => document.querySelector(selector);
const state = { user: null, conversations: [], selected: null, messages: new Map(), pending: new Map(), socket: null, reconnect: null, heartbeat: null, poll: null, mode: 'login', kind: 'direct', invitations: [] };
let toastTimer;

function toast(message) {
  const el = $('#toast'); el.textContent = message; el.classList.add('visible');
  clearTimeout(toastTimer); toastTimer = setTimeout(() => el.classList.remove('visible'), 3500);
}
async function request(path, options = {}) {
  const response = await fetch(path, { ...options, headers: { ...(options.body ? { 'Content-Type': 'application/json' } : {}), ...options.headers } });
  const text = await response.text(); let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch { data = {}; }
  if (!response.ok) {
    const error = new Error(({ invalid_credentials: '邮箱或密码不正确', email_already_registered: '该邮箱已注册', invalid_request: '输入无效，请检查后重试', forbidden: '没有权限执行此操作', conflict: '当前状态已发生变化' })[data.code] || (response.status === 429 ? '操作太频繁，请稍后重试' : response.status >= 500 ? '服务暂不可用，请稍后重试' : data.message || '操作失败，请重试'));
    error.status = response.status; throw error;
  }
  return data;
}
const post = (path, data, method = 'POST') => request(path, { method, body: JSON.stringify(data) });
function element(tag, className, text) { const node = document.createElement(tag); if (className) node.className = className; if (text !== undefined) node.textContent = text; return node; }
function title(c) { return c.type === 'DIRECT' ? (c.peer_name || `用户 ${c.peer_id}`) : `群聊 ${c.id}`; }
function initials(c) { return c.type === 'GROUP' ? '群' : (c.peer_name || '人').trim().slice(0, 1).toUpperCase(); }
function showAuth() {
  state.user = null; state.selected = null; state.conversations = []; state.messages.clear(); state.pending.clear();
  clearInterval(state.poll); clearInterval(state.heartbeat); clearTimeout(state.reconnect);
  if (state.socket) { state.socket.onclose = null; state.socket.close(); state.socket = null; }
  $('#app-view').hidden = true; $('#auth-view').hidden = false; $('#app-view').classList.remove('chat-open');
}
function showApp(user) {
  state.user = user; $('#auth-view').hidden = true; $('#app-view').hidden = false; $('#my-id').textContent = `用户 ID · ${user}`;
  $('#active-chat').hidden = true; $('#empty-chat').hidden = false;
  refreshAll(); connect(); state.poll = setInterval(refreshAll, 15000);
}
function setMode(mode) {
  state.mode = mode; const register = mode === 'register';
  $('#auth-title').textContent = register ? '创建账号' : '欢迎回来';
  $('#auth-description').textContent = register ? '加入 GoIM，开始一段新对话。' : '登录账号，继续你的对话。';
  $('#auth-submit').textContent = register ? '创建账号' : '登录';
  $('#auth-switch-label').textContent = register ? '已有账号？' : '还没有账号？';
  $('#auth-switch').textContent = register ? '直接登录' : '创建账号';
  $('#name-field').hidden = !register; $('#name-field input').required = register;
  $('#auth-form input[name=password]').autocomplete = register ? 'new-password' : 'current-password'; $('#auth-error').textContent = '';
}
$('#auth-switch').addEventListener('click', () => setMode(state.mode === 'login' ? 'register' : 'login'));
$('#auth-form').addEventListener('submit', async (event) => {
  event.preventDefault(); const button = $('#auth-submit'); const data = Object.fromEntries(new FormData(event.currentTarget)); button.disabled = true; $('#auth-error').textContent = '';
  try {
    if (state.mode === 'register') { await post('/v1/auth/register', data); }
    const result = await post('/session/login', { email: data.email, password: data.password });
    $('#auth-form').reset(); showApp(result.user_id);
  } catch (error) { $('#auth-error').textContent = error.message; } finally { button.disabled = false; }
});
$('#logout').addEventListener('click', async () => { try { await post('/session/logout', {}); } catch (error) { toast(error.message); return; } showAuth(); });

async function refreshAll() {
  if (!state.user) return;
  const user = state.user;
  try {
    const [list, invitations] = await Promise.all([request('/v1/conversations'), loadInvitations()]);
    if (user !== state.user) return;
    state.conversations = list.conversations; state.invitations = invitations;
    renderList(); renderInvitations();
  } catch (error) { if (error.status === 401) { showAuth(); toast('登录已过期，请重新登录'); } else toast(error.message); }
}
async function loadInvitations() {
  const invitations = []; let after = 0, page;
  do {
    page = (await request(`/v1/group-invitations?after_id=${after}&limit=100`)).invitations || [];
    invitations.push(...page);
    if (page.length) after = page[page.length - 1].id;
  } while (page.length === 100);
  return invitations;
}
function renderList() {
  const list = $('#conversation-list'); list.replaceChildren();
  const search = $('#search').value.trim().toLowerCase(); const visible = state.conversations.filter(c => `${title(c)} ${c.id}`.toLowerCase().includes(search));
  $('#conversation-count').textContent = state.conversations.length;
  if (!visible.length) { list.append(element('div', 'list-empty', search ? '没有找到匹配的会话' : '还没有会话，点击右上角开始吧。')); return; }
  for (const c of visible) {
    const button = element('button', `conversation-item${c.id === state.selected ? ' selected' : ''}`); button.type = 'button';
    const avatar = element('div', `avatar${c.type === 'GROUP' ? ' group' : ''}`, initials(c));
    const details = element('div', 'conversation-details'); details.append(element('strong', '', title(c)), element('small', '', c.type === 'GROUP' ? `群聊 · ID ${c.id}` : `用户 ID · ${c.peer_id}`));
    button.append(avatar, details); const unread = c.max_sequence - c.last_read_sequence;
    if (unread > 0) button.append(element('span', 'badge', unread > 99 ? '99+' : String(unread)));
    button.addEventListener('click', () => selectConversation(c.id)); list.append(button);
  }
}
$('#search').addEventListener('input', renderList); $('#refresh-list').addEventListener('click', refreshAll);
async function selectConversation(id) {
  state.selected = id; $('#app-view').classList.add('chat-open'); $('#empty-chat').hidden = true; $('#active-chat').hidden = false;
  const c = state.conversations.find(item => item.id === id); if (!c) return;
  $('#chat-name').textContent = title(c); $('#chat-subtitle').textContent = c.type === 'GROUP' ? `群聊 · 会话 ID ${id}` : `用户 ID · ${c.peer_id}`;
  $('#chat-avatar').textContent = initials(c); $('#chat-avatar').classList.toggle('group', c.type === 'GROUP'); $('#add-member').hidden = c.type !== 'GROUP';
  renderList(); renderMessages();
  await loadHistory(id);
}
async function loadHistory(id) {
  try {
    let after = 0, page;
    do {
      page = (await request(`/v1/conversations/${id}/messages?after_sequence=${after}&limit=100`)).messages || [];
      for (const m of page) mergeMessage(m);
      if (page.length) after = page[page.length - 1].sequence;
      if (state.selected === id) renderMessages();
    } while (page.length === 100 && state.user);
  } catch (error) { toast(error.message); }
}
function mergeMessage(m) {
  const id = m.id || m.message_id; if (!id) return;
  if (!state.messages.has(m.conversation_id)) state.messages.set(m.conversation_id, new Map());
  state.messages.get(m.conversation_id).set(id, { ...m, id });
}
function renderMessages() {
  const id = state.selected; if (!id) return; const container = $('#messages'); container.replaceChildren();
  const items = [...(state.messages.get(id)?.values() || [])].sort((a, b) => a.sequence - b.sequence);
  if (!items.length && ![...state.pending.values()].some(m => m.conversation_id === id)) container.append(element('div', 'message-day', '这里还没有消息，打个招呼吧'));
  else container.append(element('div', 'message-day', '会话消息'));
  for (const m of items) appendMessage(container, m);
  for (const m of state.pending.values()) if (m.conversation_id === id) appendMessage(container, m);
  $('#message-scroll').scrollTop = $('#message-scroll').scrollHeight;
  if (items.length && !document.hidden && $('#active-chat').getClientRects().length) markRead(id, items[items.length - 1].sequence);
}
function appendMessage(container, m) {
  const mine = m.sender_id === state.user; const row = element('div', `message-row${mine ? ' mine' : ''}`);
  row.append(element('div', 'avatar', mine ? '我' : String(m.sender_id).slice(-2)));
  const body = element('div', 'message-body'); body.append(element('div', 'message-meta', mine ? '我' : `用户 ${m.sender_id}`), element('div', 'bubble', m.content));
  if (m.status) {
    const status = element('div', `message-status${m.status === 'failed' ? ' failed' : ''}`, m.status === 'failed' ? '发送失败，点击重试' : '发送中');
    if (m.status === 'failed') { status.tabIndex = 0; status.setAttribute('role', 'button'); status.addEventListener('click', () => sendPending(m)); status.addEventListener('keydown', e => { if (e.key === 'Enter' || e.key === ' ') sendPending(m); }); }
    body.append(status);
  }
  row.append(body); container.append(row);
}
async function markRead(id, sequence) {
  const c = state.conversations.find(item => item.id === id); if (!c || sequence <= c.last_read_sequence) return;
  try { const result = await post(`/v1/conversations/${id}/read`, { sequence }, 'PUT'); c.last_read_sequence = Math.max(c.last_read_sequence, result.last_read_sequence); renderList(); } catch { /* A later render or refresh can retry the read cursor. */ }
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) { renderMessages(); if (state.selected) loadHistory(state.selected); refreshAll(); } });
$('#back').addEventListener('click', () => $('#app-view').classList.remove('chat-open'));

function connect() {
  if (!state.user) return;
  const socket = new WebSocket(`${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/ws`); state.socket = socket; setConnection(false, '连接中');
  socket.onopen = () => { setConnection(true, '已连接'); clearInterval(state.heartbeat); state.heartbeat = setInterval(() => { if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'PING' })); }, 20000); if (state.selected) loadHistory(state.selected); refreshAll(); };
  socket.onmessage = event => {
    let frame; try { frame = JSON.parse(event.data); } catch { return; }
    if (frame.type === 'MESSAGE') { mergeMessage(frame); if (frame.conversation_id === state.selected) renderMessages(); refreshAll(); }
    if (frame.type === 'ACK') {
      const pending = state.pending.get(frame.client_message_id); if (!pending) return;
      state.pending.delete(frame.client_message_id); mergeMessage({ id: frame.message_id, conversation_id: pending.conversation_id, sequence: frame.sequence, sender_id: state.user, content: pending.content });
      if (state.selected === pending.conversation_id) renderMessages(); refreshAll();
    }
    if (frame.type === 'ERROR') { const pending = state.pending.get(frame.client_message_id); if (pending) { pending.status = 'failed'; renderMessages(); } else toast('消息同步失败，请刷新会话'); }
  };
  socket.onclose = () => { clearInterval(state.heartbeat); setConnection(false, '连接已断开'); for (const m of state.pending.values()) m.status = 'failed'; renderMessages(); if (state.user) state.reconnect = setTimeout(connect, 3000); };
  socket.onerror = () => socket.close();
}
function setConnection(online, label) { $('#connection-dot').classList.toggle('online', online); $('#connection-label').textContent = label; }
function sendPending(message) {
  if (!state.socket || state.socket.readyState !== WebSocket.OPEN) { message.status = 'failed'; renderMessages(); toast('连接尚未恢复，请稍后重试'); return; }
  message.status = 'pending'; state.socket.send(JSON.stringify({ type: 'SEND', client_message_id: message.client_message_id, conversation_id: message.conversation_id, content: message.content })); renderMessages();
}
$('#message-form').addEventListener('submit', event => {
  event.preventDefault(); const input = $('#message-input'); const content = input.value.trim(); if (!content || !state.selected) return;
  if (new TextEncoder().encode(content).length > 65535) { toast('消息不能超过 65535 字节'); return; }
  const client_message_id = crypto.randomUUID(); const message = { client_message_id, conversation_id: state.selected, sender_id: state.user, content, status: 'pending' };
  state.pending.set(client_message_id, message); input.value = ''; sendPending(message);
});
$('#message-input').addEventListener('keydown', event => { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); $('#message-form').requestSubmit(); } });

function openCreate() { $('#create-form').reset(); $('#create-error').textContent = ''; setKind('direct'); $('#create-dialog').showModal(); }
$('#new-conversation').addEventListener('click', openCreate); $('#empty-new').addEventListener('click', openCreate);
function setKind(kind) {
  state.kind = kind; document.querySelectorAll('[data-kind]').forEach(button => button.classList.toggle('selected', button.dataset.kind === kind));
  $('#create-label').firstChild.textContent = kind === 'direct' ? '对方用户 ID' : '成员用户 ID';
  $('#create-ids').placeholder = kind === 'direct' ? '输入用户 ID' : '多个 ID 用逗号分隔';
  $('#create-hint').textContent = kind === 'direct' ? '输入对方的用户 ID 开始对话。' : '输入要加入群聊的用户 ID，以逗号分隔。';
}
document.querySelectorAll('[data-kind]').forEach(button => button.addEventListener('click', () => setKind(button.dataset.kind)));
$('#create-form').addEventListener('submit', async event => {
  event.preventDefault(); const raw = $('#create-ids').value.trim(); const parts = raw.split(/[,，\s]+/); const ids = parts.map(Number);
  if (!parts.every(part => /^\d+$/.test(part)) || ids.some(id => !Number.isSafeInteger(id) || id < 1) || (state.kind === 'direct' && ids.length !== 1)) { $('#create-error').textContent = '请输入有效的用户 ID'; return; }
  const button = event.currentTarget.querySelector('[type=submit]'); button.disabled = true; $('#create-error').textContent = '';
  try { const result = state.kind === 'direct' ? await post('/v1/conversations/direct', { peer_id: ids[0] }) : await post('/v1/groups', { member_ids: ids }); $('#create-dialog').close(); await refreshAll(); await selectConversation(result.conversation.id); }
  catch (error) { $('#create-error').textContent = error.message; } finally { button.disabled = false; }
});
$('#add-member').addEventListener('click', () => { $('#member-form').reset(); $('#member-error').textContent = ''; $('#member-dialog').showModal(); });
$('#member-form').addEventListener('submit', async event => {
  event.preventDefault(); const raw = $('#member-id').value.trim(); const user_id = Number(raw); if (!/^\d+$/.test(raw) || !Number.isSafeInteger(user_id) || user_id < 1) { $('#member-error').textContent = '请输入有效的用户 ID'; return; }
  const button = event.currentTarget.querySelector('[type=submit]'); button.disabled = true;
  try { const result = await post(`/v1/groups/${state.selected}/members`, { user_id }); $('#member-dialog').close(); toast(result.invitation ? '邀请已发送，等待对方接受' : '成员已加入'); }
  catch (error) { $('#member-error').textContent = error.message; } finally { button.disabled = false; }
});
function renderInvitations() {
  const badge = $('#invitation-count'); badge.hidden = !state.invitations.length; badge.textContent = state.invitations.length > 99 ? '99+' : state.invitations.length;
  const list = $('#invitations-list'); list.replaceChildren(); if (!state.invitations.length) { list.append(element('p', 'list-empty', '暂时没有待处理的邀请。')); return; }
  for (const invitation of state.invitations) {
    const row = element('div', 'invitation-row'); row.append(element('strong', '', `群聊 ${invitation.conversation_id}`), element('span', '', `用户 ${invitation.inviter_id} 邀请你加入`));
    const actions = element('div', 'invitation-actions');
    for (const [label, accept] of [['接受', true], ['拒绝', false]]) {
      const button = element('button', accept ? 'accept' : '', label); button.type = 'button'; button.addEventListener('click', async () => {
        button.disabled = true; try { await post(`/v1/group-invitations/${invitation.id}`, { accept }, 'PUT'); await refreshAll(); toast(accept ? '已加入群聊' : '已拒绝邀请'); } catch (error) { toast(error.message); button.disabled = false; }
      }); actions.append(button);
    }
    row.append(actions); list.append(row);
  }
}
$('#invitations-button').addEventListener('click', () => { renderInvitations(); $('#invite-dialog').showModal(); refreshAll(); });
document.querySelectorAll('.close-dialog').forEach(button => button.addEventListener('click', () => button.closest('dialog').close()));
request('/session').then(data => showApp(data.user_id)).catch(error => { showAuth(); if (error.status !== 401) toast(error.message); });
