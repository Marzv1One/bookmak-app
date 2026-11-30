<script>
  import { onMount } from 'svelte';

  const storageKey = 'bookmarks.access_token';
  const pageSize = 20;
  const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' });

  let mode = $state('login');
  let email = $state('');
  let password = $state('');
  let token = $state('');
  let user = $state(null);
  let busy = $state(false);
  let starting = $state(true);
  let error = $state('');
  let items = $state([]);
  let offset = $state(0);
  let editing = $state(null);
  let draft = $state({ title: '', url: '', notes: '' });

  const fields = ['title', 'url', 'notes'];
  let changed = $derived(editing && fields.some((field) => draft[field] !== editing[field]));

  class APIError extends Error {
    constructor(status, message) {
      super(message);
      this.status = status;
    }
  }

  async function api(path, { method = 'GET', body } = {}) {
    const headers = { Accept: 'application/json' };
    if (token) headers.Authorization = `Bearer ${token}`;
    if (body !== undefined) headers['Content-Type'] = 'application/json';

    let response;
    try {
      response = await fetch(`/api/v1${path}`, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body)
      });
    } catch {
      throw new Error('Could not reach the server. Please try again.');
    }
    if (response.status === 204) return;
    const data = await response.json().catch(() => null);
    if (!response.ok) {
      throw new APIError(response.status, data?.error?.message ?? `Request failed (${response.status}).`);
    }
    if (data === null) throw new Error('The server did not return JSON.');
    return data;
  }

  function rememberAccessToken(value) {
    token = value;
    // This demo persists access tokens so a reload retains the session.
    try {
      if (value) localStorage.setItem(storageKey, value);
      else localStorage.removeItem(storageKey);
    } catch {
      // Use the in-memory token if browser storage is unavailable.
    }
  }

  function resetDraft() {
    editing = null;
    draft = { title: '', url: '', notes: '' };
  }

  function signOut() {
    rememberAccessToken('');
    user = null;
    password = '';
    mode = 'login';
    items = [];
    offset = 0;
    error = '';
    resetDraft();
  }

  async function run(action) {
    if (busy) return;
    busy = true;
    error = '';
    try {
      await action();
    } catch (cause) {
      if (cause instanceof APIError && cause.status === 401 && token) {
        signOut();
        error = 'Your session expired or is invalid. Please sign in again.';
      } else {
        error = cause.message;
      }
    } finally {
      busy = false;
    }
  }

  async function loadPage(nextOffset = offset) {
    const result = await api(`/bookmarks?limit=${pageSize}&offset=${nextOffset}`);
    items = result.items;
    offset = result.offset;
  }

  onMount(() => {
    try {
      token = localStorage.getItem(storageKey) ?? '';
    } catch {
      // Storage may be unavailable in private or restricted browsing contexts.
    }
    if (!token) {
      starting = false;
      return;
    }
    void run(async () => {
      user = await api('/me');
      await loadPage(0);
    }).finally(() => (starting = false));
  });

  function changeMode(nextMode) {
    mode = nextMode;
    error = '';
    password = '';
  }

  function authenticate(event) {
    event.preventDefault();
    void run(async () => {
      const result = await api(`/auth/${mode}`, { method: 'POST', body: { email, password } });
      rememberAccessToken(result.access_token);
      user = result.user;
      password = '';
      await loadPage(0);
    });
  }

  function startEdit(id) {
    void run(async () => {
      editing = await api(`/bookmarks/${encodeURIComponent(id)}`);
      const { title, url, notes } = editing;
      draft = { title, url, notes };
    });
  }

  function saveBookmark(event) {
    event.preventDefault();
    void run(async () => {
      if (editing) {
        const body = Object.fromEntries(fields.filter((field) => draft[field] !== editing[field])
          .map((field) => [field, draft[field]]));
        if (!Object.keys(body).length) return;
        const updated = await api(`/bookmarks/${encodeURIComponent(editing.id)}`, {
          method: 'PATCH', body
        });
        items = items.map((item) => item.id === updated.id ? updated : item);
        resetDraft();
      } else {
        await api('/bookmarks', { method: 'POST', body: draft });
        resetDraft();
        await loadPage(0);
      }
    });
  }

  function deleteBookmark(item) {
    if (busy || !window.confirm(`Delete “${item.title}”?`)) return;
    void run(async () => {
      await api(`/bookmarks/${encodeURIComponent(item.id)}`, { method: 'DELETE' });
      if (editing?.id === item.id) resetDraft();
      items = items.filter(({ id }) => id !== item.id);
      await loadPage(!items.length && offset > 0 ? Math.max(0, offset - pageSize) : offset);
    });
  }

  function safeLink(value) {
    try {
      const link = new URL(value);
      if (link.protocol === 'http:' || link.protocol === 'https:') return link.href;
    } catch {
      // Render server data as text if it is not a safe external link.
    }
    return null;
  }
</script>

<header class="masthead">
  <div class="masthead-inner">
    <h1>Bookmarks</h1>
    {#if user}
      <div class="account">
        <span>{user.email}</span>
        <button type="button" class="secondary" onclick={signOut} disabled={busy}>Sign out</button>
      </div>
    {/if}
  </div>
</header>

<main>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if starting}
    <p role="status">Loading your bookmarks…</p>
  {:else if !user}
    <section class="panel auth" aria-labelledby="auth-heading">
      <div class="mode">
        <button type="button" class="secondary" aria-pressed={mode === 'login'}
          onclick={() => changeMode('login')} disabled={busy}>Sign in</button>
        <button type="button" class="secondary" aria-pressed={mode === 'register'}
          onclick={() => changeMode('register')} disabled={busy}>Register</button>
      </div>
      <h2 id="auth-heading">{mode === 'login' ? 'Sign in' : 'Create your account'}</h2>
      <p class="muted">Save and organize your links in one place.</p>
      <form onsubmit={authenticate}>
        <label>
          Email
          <input type="email" name="email" bind:value={email} required autocomplete="email" />
        </label>
        <label>
          Password
          <input type="password" name="password" bind:value={password} required
            minlength={mode === 'register' ? 8 : undefined}
            autocomplete={mode === 'register' ? 'new-password' : 'current-password'} />
        </label>
        {#if mode === 'register'}<p class="hint">Use at least eight characters.</p>{/if}
        <button type="submit" disabled={busy}>{mode === 'login' ? 'Sign in' : 'Create account'}</button>
      </form>
    </section>
  {:else}
    <div class="workspace" aria-busy={busy}>
      <section class="panel editor" aria-labelledby="edit-heading">
        <h2 id="edit-heading">{editing ? 'Edit bookmark' : 'Add a bookmark'}</h2>
        <form onsubmit={saveBookmark}>
          <label>
            Title
            <input type="text" bind:value={draft.title} required maxlength="200" />
          </label>
          <label>
            URL
            <input type="url" bind:value={draft.url} required maxlength="2048"
              placeholder="https://example.com/" />
          </label>
          <label>
            Notes <span class="muted">(optional)</span>
            <textarea bind:value={draft.notes} maxlength="4000" rows="3"></textarea>
          </label>
          <div class="actions">
            <button type="submit" disabled={busy || (editing && !changed)}>
              {editing ? 'Save changes' : 'Add bookmark'}
            </button>
            {#if editing}
              <button type="button" class="secondary" onclick={resetDraft} disabled={busy}>Cancel</button>
            {/if}
          </div>
        </form>
      </section>
      <section class="panel shelf" aria-labelledby="list-heading">
        <h2 id="list-heading">Your bookmarks</h2>
        {#if !items.length}
          <p class="muted">{offset ? 'No bookmarks on this page.' : 'No bookmarks yet.'}</p>
        {:else}
          <ul>
            {#each items as item (item.id)}
              {@const href = safeLink(item.url)}
              <li>
                <div class="item-heading">
                  <h3>{item.title}</h3>
                  <time datetime={item.created_at}>{dateFormat.format(new Date(item.created_at))}</time>
                </div>
                {#if href}
                  <a href={href} target="_blank" rel="noopener noreferrer">{item.url}</a>
                {:else}
                  <span>{item.url}</span>
                {/if}
                {#if item.notes}<p class="notes">{item.notes}</p>{/if}
                <div class="actions">
                  <button type="button" class="secondary" onclick={() => startEdit(item.id)} disabled={busy}>
                    Edit<span class="sr-only"> {item.title}</span>
                  </button>
                  <button type="button" class="danger" onclick={() => deleteBookmark(item)} disabled={busy}>
                    Delete<span class="sr-only"> {item.title}</span>
                  </button>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
        {#if offset > 0 || items.length === pageSize}
          <nav aria-label="Bookmark pages" class="actions">
            <button type="button" class="secondary" disabled={busy || offset === 0}
              onclick={() => run(() => loadPage(Math.max(0, offset - pageSize)))}>Previous</button>
            <button type="button" class="secondary" disabled={busy || items.length < pageSize}
              onclick={() => run(() => loadPage(offset + pageSize))}>Next</button>
          </nav>
        {/if}
      </section>
    </div>
  {/if}
</main>

<style>
  :global(*) { box-sizing: border-box; }
  :global(body) {
    margin: 0;
    background: #f5f7f4;
    color: #20352e;
    font: 1rem/1.5 system-ui, sans-serif;
  }
  .masthead { background: #173b34; color: white; }
  .masthead-inner, main { max-width: 72rem; margin: 0 auto; padding: 1.25rem; }
  .masthead-inner, .account, .item-heading, .actions, .mode {
    display: flex;
    gap: 0.65rem;
    align-items: center;
    flex-wrap: wrap;
  }
  .masthead-inner, .item-heading { justify-content: space-between; }
  .account { overflow-wrap: anywhere; }
  h1, h2, h3 { line-height: 1.2; margin: 0; }
  h2 { font-size: 1.35rem; }
  h3 { font-size: 1.1rem; }
  .workspace { display: grid; gap: 1.25rem; grid-template-columns: 1fr; }
  @media (min-width: 48rem) {
    .workspace { grid-template-columns: minmax(16rem, 1fr) minmax(0, 1.8fr); align-items: start; }
  }
  .panel { min-width: 0; background: white; padding: 1.3rem; border: 1px solid #ccd8d1; border-radius: 0.7rem; }
  .auth { max-width: 28rem; margin: 1rem auto; }
  .mode { margin-bottom: 1.25rem; }
  .mode button[aria-pressed='true'] { box-shadow: inset 0 -0.23rem #28705e; }
  .muted, .hint, time { color: #4f625a; }
  .hint { font-size: 0.925rem; margin: 0; }
  form { display: grid; gap: 0.85rem; margin-top: 1rem; }
  label { display: flex; flex-direction: column; gap: 0.2rem; }
  label span { display: contents; }
  input, textarea, button { font: inherit; }
  input, textarea { width: 100%; padding: 0.5rem 0.6rem; border: 1px solid #758b81; border-radius: 0.3rem; }
  textarea { resize: vertical; }
  button {
    color: white;
    background: #185847;
    border: 1px solid transparent;
    padding: 0.4rem 0.7rem;
    border-radius: 0.3rem;
    cursor: pointer;
    justify-self: start;
  }
  button:disabled { opacity: 0.6; cursor: default; }
  .secondary { color: #193e34; background: #edf4ef; border-color: #829d90; }
  .danger { color: #852c27; background: #fff6f5; border-color: #cd9c98; }
  .error { padding: 0.75rem; color: #852c27; background: #fff1ef; border: 1px solid #cd9c98; border-radius: 0.3rem; }
  ul { list-style: none; margin: 0; padding: 0; }
  li { border-top: 1px solid #dde5e0; padding-top: 1rem; margin: 1rem 0; overflow-wrap: anywhere; }
  li .actions { margin-top: 0.6rem; }
  a { color: #185847; }
  time { font-size: 0.875rem; }
  .notes { white-space: pre-wrap; margin: 0.4rem 0; }
  .sr-only { position: absolute; width: 1px; height: 1px; clip-path: inset(50%); overflow: hidden; white-space: nowrap; }
</style>
