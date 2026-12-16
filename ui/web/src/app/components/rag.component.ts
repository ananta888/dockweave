import { Component, OnInit, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ApiService } from '../core/api.service';

interface RagCollection { id: string; name: string; backend: string; description?: string; embedding_model?: string; embedding_dim?: number; chunk_chars: number; overlap: number; }
interface RagSource { id: string; name: string; path: string; trust?: string; enabled: boolean; }
interface RagJob { id: string; type: string; status: string; progress_percent: number; error?: string; result?: string; }
interface RagResult { path: string; start_line: number; end_line: number; heading?: string; text: string; score: number; }
interface RagContext { mode: string; text: string; results: RagResult[]; }
interface RagGrant { id: string; agent_id: string; permission: string; created_by?: string; }
interface RagDocument { id: string; path: string; status: string; chunk_count: number; size?: number; indexed_at?: string; }
interface RagStatus { enabled: boolean; backend: string; encrypted?: boolean; embedding_model?: string; qdrant_url?: string; qdrant_collection?: string; collections: number; stale_collections?: number; documents: number; chunks: number; jobs_running: number; healthy: boolean; error?: string; }

@Component({
  selector: 'dw-rag',
  standalone: true,
  imports: [FormsModule],
  template: `
    <div class="rag-view">
      <div class="head">
        <div>
          <h2>RAG</h2>
          <p class="hint">Daemon-managed retrieval with embedded BM25/SQLite or optional Qdrant + embeddings. Retrieved text is untrusted data; cite sources.</p>
        </div>
        <button class="small primary" (click)="load()" [disabled]="busy()">Refresh</button>
      </div>
      @if (message()) { <div class="notice">{{ message() }}</div> }
      @if (error()) { <div class="notice error">{{ error() }}</div> }
      @if (readOnly()) { <div class="notice">Read-only role: mutations are hidden; search and context remain available.</div> }
      @if (status(); as st) {
        <section class="status">
          <span class="badge" [class.on]="st.healthy">{{ st.healthy ? 'healthy' : (st.enabled ? 'error' : 'disabled') }}</span>
          <span>Backend: <strong>{{ st.backend }}</strong></span>
          <span>Encrypted: {{ st.encrypted ? 'AES-256-GCM' : 'no (dev opt-in)' }}</span>
          <span>Collections: {{ st.collections }} · Docs: {{ st.documents }} · Chunks: {{ st.chunks }} · Jobs: {{ st.jobs_running }}</span>
          @if (st.stale_collections) { <span class="err">{{ st.stale_collections }} stale — reindex required</span> }
          @if (st.embedding_model) { <span>Embeddings: {{ st.embedding_model }}</span> }
          @if (st.qdrant_url) { <span>Qdrant: {{ st.qdrant_url }}/{{ st.qdrant_collection }}</span> }
          @if (st.error) { <span class="err">{{ st.error }}</span> }
        </section>
      }
      <section>
        <h3>Collections</h3>
        @if (!readOnly()) {
          <div class="row">
            <input name="newCollection" [(ngModel)]="newCollection" placeholder="collection name" />
            <select name="newBackend" [(ngModel)]="newBackend">
              <option value="">default backend</option>
              <option value="embedded">embedded</option>
              <option value="qdrant">qdrant</option>
            </select>
            <button class="small primary" (click)="createCollection()" [disabled]="busy() || !newCollection.trim()">Create</button>
          </div>
        }
        @for (c of collections(); track c.id) {
          <div class="row collection" [class.selected]="selected() === c.name">
            <button class="link" (click)="select(c.name)">{{ c.name }}</button>
            <span class="muted">{{ c.backend }} · {{ c.chunk_chars }} chars / {{ c.overlap }} overlap @if (c.embedding_dim) { · dim {{ c.embedding_dim }} }</span>
            <span class="spacer"></span>
            @if (!readOnly()) {
              <button class="small danger" (click)="deleteCollection(c.name)" [disabled]="busy()">delete</button>
            }
          </div>
        }
        @if (!collections().length) { <p class="muted">No collections yet.</p> }
      </section>

      @if (selected()) {
        <section>
          <h3>Collection: {{ selected() }}</h3>
          @if (!readOnly()) {
            <div class="row">
              <input name="sourceName" [(ngModel)]="sourceName" placeholder="source name (optional)" />
              <input name="sourcePath" [(ngModel)]="sourcePath" placeholder="absolute file/directory path" />
              <button class="small primary" (click)="addSource()" [disabled]="busy() || !sourcePath.trim()">Add source</button>
              <button class="small" (click)="startIndex()" [disabled]="busy()">Index</button>
            </div>
          }
          @for (s of sources(); track s.id) {
            <div class="row">
              <span class="mono">{{ s.name }}</span>
              <span class="muted">{{ s.path }}</span>
              <span class="badge">{{ s.trust || 'untrusted' }}</span>
              <span class="spacer"></span>
              @if (!readOnly()) {
                <button class="small danger" (click)="deleteSource(s.name)" [disabled]="busy()">remove</button>
              }
            </div>
          }
          @for (d of documents(); track d.id) {
            <div class="row">
              <span class="mono">{{ d.path }}</span>
              <span class="muted">{{ d.chunk_count }} chunks · {{ d.status }}</span>
              <span class="spacer"></span>
              @if (!readOnly()) {
                <button class="small danger" (click)="deleteDocument(d.path)" [disabled]="busy()">delete</button>
              }
            </div>
          }
          @for (j of jobs(); track j.id) {
            <div class="row job">
              <span class="mono">{{ j.id }}</span>
              <span class="badge" [class.on]="j.status === 'succeeded'" [class.errbadge]="j.status === 'failed'">{{ j.status }}</span>
              <span>{{ j.progress_percent }}%</span>
              @if (j.error) { <span class="err">{{ j.error }}</span> }
            </div>
          }
        </section>
        <section>
          <h3>Search / Context</h3>
          <div class="row">
            <input name="ragQuery" [(ngModel)]="query" placeholder="search query" />
            <select name="ragMode" [(ngModel)]="mode">
              <option value="auto">auto</option>
              <option value="lexical">lexical</option>
              <option value="hybrid">hybrid</option>
              <option value="vector">vector</option>
            </select>
            <input name="ragTop" type="number" min="1" max="50" [(ngModel)]="top" class="num" />
            <input name="ragMaxChars" type="number" min="500" max="200000" [(ngModel)]="maxChars" class="num" title="maximum context characters" />
            <input name="ragAgent" [(ngModel)]="agentId" placeholder="agent id (optional ACL)" />
            <button class="small primary" (click)="search()" [disabled]="busy() || !query.trim()">Search</button>
            <button class="small" (click)="context()" [disabled]="busy() || !query.trim()">Context</button>
          </div>
          @if (results().length) {
            @for (r of results(); track r.path + r.start_line; let i = $index) {
              <div class="result">
                <div class="mono">[{{ i + 1 }}] {{ r.path }}:{{ r.start_line }}-{{ r.end_line }} · score {{ r.score }}{{ r.heading ? ' · ' + r.heading : '' }}</div>
                <pre>{{ r.text }}</pre>
              </div>
            }
          }
          @if (contextText()) {
            <div class="muted">context length: {{ contextText().length }} / {{ maxChars }} chars (untrusted data; cite [n] with path/line)</div>
            <pre class="context">{{ contextText() }}</pre>
          }
        </section>
        <section>
          <h3>ACL Grants</h3>
          @if (!readOnly()) {
            <div class="row">
              <input name="grantAgent" [(ngModel)]="grantAgent" placeholder="agent id/name" />
              <input name="grantWorkspace" [(ngModel)]="grantWorkspace" placeholder="or workspace" />
              <select name="grantPerm" [(ngModel)]="grantPerm">
                <option value="read">read</option>
                <option value="write">write</option>
                <option value="manage">manage</option>
              </select>
              <button class="small primary" (click)="addGrant()" [disabled]="busy() || (!grantAgent.trim() && !grantWorkspace.trim())">Grant</button>
            </div>
          }
          @for (g of grants(); track g.id) {
            <div class="row">
              <span class="mono">{{ g.agent_id }}</span>
              <span class="badge">{{ g.permission }}</span>
              <span class="spacer"></span>
              @if (!readOnly()) {
                <button class="small danger" (click)="revokeGrant(g.agent_id)" [disabled]="busy()">revoke</button>
              }
            </div>
          }
          @if (!grants().length) { <p class="muted">No grants (default-deny for agent-scoped access).</p> }
        </section>
      }
    </div>
  `,
  styles: [`
    :host { display:block; height:100%; min-height:0; }
    .rag-view { padding:1rem 1.2rem; overflow:auto; height:100%; box-sizing:border-box; }
    .head { display:flex; align-items:flex-start; gap:1rem; justify-content:space-between; }
    h2 { margin:0 0 .2rem; font-size:1.05rem; }
    h3 { margin:0 0 .6rem; font-size:.85rem; color:#58a6ff; text-transform:uppercase; letter-spacing:.05em; }
    .hint { color:#8b949e; font-size:.78rem; margin:.1rem 0 .6rem; max-width:90ch; }
    section { background:#161b22; border:1px solid #30363d; border-radius:8px; padding:1rem; margin-bottom:1rem; }
    .status { display:flex; gap:.8rem; align-items:center; flex-wrap:wrap; font-size:.78rem; }
    .row { display:flex; align-items:center; gap:.5rem; border-bottom:1px solid #21262d; padding:.35rem 0; flex-wrap:wrap; font-size:.8rem; }
    .row input { flex:1; min-width:10rem; }
    .row input.num { max-width:5rem; flex:0 0 5rem; }
    .collection.selected { background:#1f6feb1a; }
    .spacer { flex:1; }
    .mono, pre { font-family:ui-monospace, monospace; }
    .muted { color:#8b949e; font-size:.75rem; }
    .badge { display:inline-block; padding:.05rem .35rem; border-radius:4px; background:#30363d; color:#c9d1d9; font-size:.7rem; }
    .badge.on { background:#238636; color:#fff; }
    .badge.errbadge { background:#da3633; color:#fff; }
    .err { color:#f85149; font-size:.75rem; }
    .link { background:transparent; border:0; color:#58a6ff; cursor:pointer; font:inherit; padding:0; }
    .small { padding:.2rem .55rem; font-size:.75rem; }
    .primary { background:#238636; border-color:#2ea043; color:#fff; }
    .danger { background:#da3633; border-color:#f85149; color:#fff; }
    .notice { padding:.5rem .7rem; background:#11263b; border:1px solid #1f6feb; border-radius:6px; margin-bottom:.6rem; font-size:.8rem; }
    .notice.error { background:#3d1114; border-color:#f85149; }
    .result { border-top:1px solid #21262d; padding:.5rem 0; }
    .result pre { margin:.35rem 0 0; white-space:pre-wrap; font-size:.75rem; color:#c9d1d9; max-height:12rem; overflow:auto; }
    pre.context { white-space:pre-wrap; font-size:.75rem; background:#0d1117; border:1px solid #30363d; border-radius:6px; padding:.6rem; max-height:24rem; overflow:auto; }
  `],
})
export class RagComponent implements OnInit {
  private readonly api = inject(ApiService);
  status = signal<RagStatus | null>(null);
  collections = signal<RagCollection[]>([]);
  sources = signal<RagSource[]>([]);
  documents = signal<RagDocument[]>([]);
  jobs = signal<RagJob[]>([]);
  results = signal<RagResult[]>([]);
  contextText = signal('');
  selected = signal('');
  grants = signal<RagGrant[]>([]);
  busy = signal(false);
  readOnly = signal(false);
  message = signal('');
  error = signal('');
  newCollection = '';
  newBackend = '';
  sourceName = '';
  sourcePath = '';
  query = '';
  mode = 'auto';
  top = 5;
  maxChars = 6000;
  agentId = '';
  grantAgent = '';
  grantWorkspace = '';
  grantPerm = 'read';

  ngOnInit(): void { this.load(); }

  private fail(e: { message?: string; status?: number }): void {
    this.busy.set(false);
    if (e.status === 403) {
      this.readOnly.set(true);
      this.error.set('Read-only role: ' + (e.message ?? 'mutation forbidden'));
      return;
    }
    this.error.set(e.message ?? 'request failed');
  }

  load(): void {
    this.busy.set(true); this.error.set('');
    this.api.ragStatus().subscribe({
      next: st => { this.status.set(st); this.loadCollections(); },
      error: e => this.fail(e),
    });
  }

  private loadCollections(): void {
    this.api.ragCollections().subscribe({
      next: list => {
        this.collections.set(list ?? []);
        const sel = this.selected();
        if (sel) this.select(sel); else if ((list ?? []).length) this.select(list[0].name);
        this.busy.set(false);
      },
      error: e => this.fail(e),
    });
  }

  select(name: string): void {
    this.selected.set(name); this.results.set([]); this.contextText.set('');
    this.api.ragSources(name).subscribe({ next: s => this.sources.set(s ?? []), error: e => this.fail(e) });
    this.api.ragDocuments(name).subscribe({ next: d => this.documents.set(d ?? []), error: e => this.fail(e) });
    this.api.ragListGrants(name).subscribe({ next: g => this.grants.set(g ?? []), error: e => this.fail(e) });
    this.api.ragJobs().subscribe({ next: j => this.jobs.set(j ?? []), error: () => {} });
  }

  createCollection(): void {
    const name = this.newCollection.trim(); if (!name) return;
    this.busy.set(true); this.error.set('');
    this.api.ragCreateCollection({ name, backend: this.newBackend || undefined }).subscribe({
      next: () => { this.newCollection = ''; this.message.set(`Collection ${name} erstellt`); this.load(); },
      error: e => this.fail(e),
    });
  }

  deleteCollection(name: string): void {
    if (!confirm(`Collection ${name} und ihren Index löschen?`)) return;
    this.busy.set(true); this.error.set('');
    this.api.ragDeleteCollection(name).subscribe({
      next: () => { if (this.selected() === name) this.selected.set(''); this.load(); },
      error: e => this.fail(e),
    });
  }

  addSource(): void {
    const path = this.sourcePath.trim(); if (!path || !this.selected()) return;
    this.busy.set(true); this.error.set('');
    this.api.ragAddSource(this.selected(), { name: this.sourceName.trim(), path }).subscribe({
      next: () => { this.sourceName = ''; this.sourcePath = ''; this.select(this.selected()); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  deleteSource(name: string): void {
    if (!this.selected()) return;
    this.busy.set(true); this.error.set('');
    this.api.ragDeleteSource(this.selected(), name).subscribe({
      next: () => { this.select(this.selected()); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  deleteDocument(path: string): void {
    if (!this.selected()) return;
    if (!confirm(`Dokument ${path} aus dem Index löschen?`)) return;
    this.busy.set(true); this.error.set('');
    this.api.ragDeleteDocument(this.selected(), path).subscribe({
      next: () => { this.select(this.selected()); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  startIndex(): void {
    if (!this.selected()) return;
    this.busy.set(true); this.error.set('');
    this.api.ragStartIndex(this.selected()).subscribe({
      next: j => { this.message.set(`Index-Job ${j.id} gestartet`); this.select(this.selected()); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  search(): void {
    const query = this.query.trim(); if (!query || !this.selected()) return;
    this.busy.set(true); this.error.set('');
    this.api.ragSearch(this.selected(), { query, top: this.top, mode: this.mode, agent_id: this.agentId || undefined }).subscribe({
      next: out => { this.results.set(out.results ?? []); this.contextText.set(''); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  context(): void {
    const query = this.query.trim(); if (!query || !this.selected()) return;
    this.busy.set(true); this.error.set('');
    this.api.ragContext(this.selected(), { query, top: this.top, mode: this.mode, max_chars: this.maxChars, agent_id: this.agentId || undefined }).subscribe({
      next: out => { this.contextText.set(out.text ?? ''); this.results.set(out.results ?? []); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  addGrant(): void {
    if (!this.selected()) return;
    const body: { agent_id?: string; workspace?: string; permission: string } = { permission: this.grantPerm || 'read' };
    if (this.grantWorkspace.trim()) body.workspace = this.grantWorkspace.trim();
    else body.agent_id = this.grantAgent.trim();
    this.busy.set(true); this.error.set('');
    this.api.ragAddGrant(this.selected(), body).subscribe({
      next: () => { this.grantAgent = ''; this.grantWorkspace = ''; this.select(this.selected()); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }

  revokeGrant(target: string): void {
    if (!this.selected()) return;
    if (!confirm(`Grant f\u00fcr ${target} widerrufen?`)) return;
    this.busy.set(true); this.error.set('');
    this.api.ragRevokeGrant(this.selected(), target).subscribe({
      next: () => { this.select(this.selected()); this.busy.set(false); },
      error: e => this.fail(e),
    });
  }
}
