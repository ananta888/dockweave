import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Observable, catchError, throwError } from 'rxjs';
import {
  Agent, AgentActivity, AgentPaths, BrokerGrant, BrokerRequestEntry, BrokerStatus,
  AgentMCP, AgentSkill, AgentTypeMCP, AgentTypeSkill, BrokerUsage, DirListing, EgressStatus, Event, FileConflict, Grant, LiveWork, MemoryInfo, MemorySnapshot,
  MountState, ProviderStatus, Workspace, SkillCatalog, SkillCatalogEntry,
} from './models';
import { HerdrStatus, HerdrPrepareResult } from './domain/integrations';
import { CredentialGrant, CredentialMint, CredentialSecret, CredentialSession, CredentialStatus } from './domain/credentials';
import { AgentUsage } from './domain/usage';

export interface AgentSpec {
  name: string;
  type: string;
  image: string;
  command?: string[];
  env_file?: string;
  agent_ro?: boolean;
  uid?: number;
  gid?: number;
  cpu_limit?: number;
  memory_mb?: number;
  network_mode?: string;
  network_profile?: string;
  runtime?: string;
  display_name?: string;
  org_unit?: string;
  role?: string;
}

@Injectable({ providedIn: 'root' })
export class ApiService {
  private readonly http = inject(HttpClient);
  private readonly base = '/api/v1';

  private req<T>(obs: Observable<T>): Observable<T> {
    return obs.pipe(catchError((err: HttpErrorResponse) => {
      const msg = err.error?.error?.message || err.error?.error || err.message || 'request failed';
      const wrapped = new Error(msg) as Error & { status?: number };
      wrapped.status = err.status;
      return throwError(() => wrapped);
    }));
  }

  health(): Observable<Record<string, unknown>> { return this.req(this.http.get<Record<string, unknown>>(`${this.base}/health`)); }

  agents(): Observable<Agent[]> { return this.req(this.http.get<Agent[]>(`${this.base}/agents`)); }
  agent(id: string): Observable<Agent> { return this.req(this.http.get<Agent>(`${this.base}/agents/${id}`)); }
  createAgent(spec: AgentSpec): Observable<Agent> { return this.req(this.http.post<Agent>(`${this.base}/agents`, spec)); }
  updateAgent(id: string, body: Record<string, unknown>): Observable<Agent> {
    return this.req(this.http.patch<Agent>(`${this.base}/agents/${id}`, body));
  }
  startAgent(id: string): Observable<Agent> { return this.req(this.http.post<Agent>(`${this.base}/agents/${id}/start`, {})); }
  stopAgent(id: string): Observable<unknown> { return this.req(this.http.post(`${this.base}/agents/${id}/stop`, {})); }
  restartAgent(id: string): Observable<Agent> { return this.req(this.http.post<Agent>(`${this.base}/agents/${id}/restart`, {})); }
  removeAgent(id: string, prune = false): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/agents/${id}?prune=${prune}`));
  }
  paths(id: string): Observable<AgentPaths> { return this.req(this.http.get<AgentPaths>(`${this.base}/agents/${id}/paths`)); }
  setAgentDir(id: string, path: string): Observable<Agent> {
    return this.req(this.http.put<Agent>(`${this.base}/agents/${id}/agent-dir`, { path }));
  }
  setNotesDir(id: string, path: string): Observable<Agent> {
    return this.req(this.http.put<Agent>(`${this.base}/agents/${id}/notes-dir`, { path }));
  }
  setEnvFile(id: string, path: string): Observable<Agent> {
    return this.req(this.http.put<Agent>(`${this.base}/agents/${id}/env-file`, { path }));
  }
  setAgentAvatar(id: string, avatar: string, svg: string): Observable<Agent> {
    return this.req(this.http.put<Agent>(`${this.base}/agents/${id}/avatar`, { avatar, svg }));
  }
  setAgentOrganization(id: string, displayName: string, orgUnit: string, role: string): Observable<Agent> {
    return this.req(this.http.put<Agent>(`${this.base}/agents/${id}/organization`, {
      display_name: displayName, org_unit: orgUnit, role,
    }));
  }
  setNetworkProfile(id: string, profile: string): Observable<Agent> {
    return this.req(this.http.put<Agent>(`${this.base}/agents/${id}/network-profile`, { profile }));
  }
  egress(id: string): Observable<EgressStatus> {
    return this.req(this.http.get<EgressStatus>(`${this.base}/agents/${id}/egress`));
  }
  session(id: string): Observable<Record<string, unknown>> {
    return this.req(this.http.get<Record<string, unknown>>(`${this.base}/agents/${id}/session`));
  }

  activity(): Observable<AgentActivity[]> { return this.req(this.http.get<AgentActivity[]>(`${this.base}/activity`)); }
  live(): Observable<{ items: LiveWork[]; now: string }> { return this.req(this.http.get<{ items: LiveWork[]; now: string }>(`${this.base}/live`)); }
  conflicts(): Observable<FileConflict[]> { return this.req(this.http.get<FileConflict[]>(`${this.base}/conflicts`)); }
  events(limit = 100): Observable<Event[]> { return this.req(this.http.get<Event[]>(`${this.base}/events?limit=${limit}`)); }
  providers(): Observable<ProviderStatus> { return this.req(this.http.get<ProviderStatus>(`${this.base}/monitor/providers`)); }

  workspaces(): Observable<Workspace[]> { return this.req(this.http.get<Workspace[]>(`${this.base}/workspaces`)); }
  registerWorkspace(name: string, path: string): Observable<Workspace> {
    return this.req(this.http.post<Workspace>(`${this.base}/workspaces`, { name, path }));
  }
  unregisterWorkspace(id: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/workspaces/${id}`)); }

  grants(): Observable<Grant[]> { return this.req(this.http.get<Grant[]>(`${this.base}/grants`)); }
  createGrant(workspace: string, agent: string, mode: string): Observable<Grant> {
    return this.req(this.http.post<Grant>(`${this.base}/grants`, { workspace, agent, mode }));
  }
  revokeGrant(id: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/grants/${id}`)); }
  mounts(agent = ''): Observable<MountState[]> {
    return this.req(this.http.get<MountState[]>(`${this.base}/mounts${agent ? `?agent=${encodeURIComponent(agent)}` : ''}`));
  }

  brokerStatus(): Observable<BrokerStatus> { return this.req(this.http.get<BrokerStatus>(`${this.base}/broker/status`)); }
  brokerGrants(agent = ''): Observable<BrokerGrant[]> {
    return this.req(this.http.get<BrokerGrant[]>(`${this.base}/broker/grants${agent ? `?agent=${encodeURIComponent(agent)}` : ''}`));
  }
  brokerRequests(): Observable<BrokerRequestEntry[]> { return this.req(this.http.get<BrokerRequestEntry[]>(`${this.base}/broker/requests`)); }
  brokerUsage(grant: string): Observable<BrokerUsage> {
    return this.req(this.http.get<BrokerUsage>(`${this.base}/broker/usage?grant=${encodeURIComponent(grant)}`));
  }

  memories(): Observable<MemoryInfo[]> { return this.req(this.http.get<MemoryInfo[]>(`${this.base}/memories`)); }
  listTypeMCP(agentType: string): Observable<AgentTypeMCP[]> { return this.req(this.http.get<AgentTypeMCP[]>(`${this.base}/agent-types/${agentType}/mcp`)); }
  addTypeMCP(agentType: string, m: Partial<AgentTypeMCP>): Observable<AgentTypeMCP> { return this.req(this.http.post<AgentTypeMCP>(`${this.base}/agent-types/${agentType}/mcp`, m)); }
  updateTypeMCP(agentType: string, id: string, m: Partial<AgentTypeMCP>): Observable<AgentTypeMCP> { return this.req(this.http.patch<AgentTypeMCP>(`${this.base}/agent-types/${agentType}/mcp/${id}`, m)); }
  deleteTypeMCP(agentType: string, id: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/agent-types/${agentType}/mcp/${id}`)); }
  listTypeSkills(agentType: string): Observable<AgentTypeSkill[]> { return this.req(this.http.get<AgentTypeSkill[]>(`${this.base}/agent-types/${agentType}/skills`)); }
  addTypeSkill(agentType: string, sk: Partial<AgentTypeSkill>): Observable<AgentTypeSkill> { return this.req(this.http.post<AgentTypeSkill>(`${this.base}/agent-types/${agentType}/skills`, sk)); }
  updateTypeSkill(agentType: string, id: string, sk: Partial<AgentTypeSkill>): Observable<AgentTypeSkill> { return this.req(this.http.patch<AgentTypeSkill>(`${this.base}/agent-types/${agentType}/skills/${id}`, sk)); }
  deleteTypeSkill(agentType: string, id: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/agent-types/${agentType}/skills/${id}`)); }
  importTypeDefaults(agentType: string): Observable<{ mcp_added: number; skills_added: number }> { return this.req(this.http.post<{ mcp_added: number; skills_added: number }>(`${this.base}/agent-types/${agentType}/import`, {})); }
  applyTypeDefaults(agent: string): Observable<{ mcp_added: number; skills_added: number }> { return this.req(this.http.post<{ mcp_added: number; skills_added: number }>(`${this.base}/agents/${agent}/apply-type-defaults`, {})); }
  listMCP(agent: string): Observable<AgentMCP[]> { return this.req(this.http.get<AgentMCP[]>(`${this.base}/agents/${agent}/mcp`)); }
  addMCP(agent: string, m: Partial<AgentMCP>): Observable<AgentMCP> { return this.req(this.http.post<AgentMCP>(`${this.base}/agents/${agent}/mcp`, m)); }
  updateMCP(agent: string, id: string, m: Partial<AgentMCP>): Observable<AgentMCP> { return this.req(this.http.patch<AgentMCP>(`${this.base}/agents/${agent}/mcp/${id}`, m)); }
  deleteMCP(agent: string, id: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/agents/${agent}/mcp/${id}`)); }
  listSkills(agent: string): Observable<AgentSkill[]> { return this.req(this.http.get<AgentSkill[]>(`${this.base}/agents/${agent}/skills`)); }
  addSkill(agent: string, sk: Partial<AgentSkill>): Observable<AgentSkill> { return this.req(this.http.post<AgentSkill>(`${this.base}/agents/${agent}/skills`, sk)); }
  updateSkill(agent: string, id: string, sk: Partial<AgentSkill>): Observable<AgentSkill> { return this.req(this.http.patch<AgentSkill>(`${this.base}/agents/${agent}/skills/${id}`, sk)); }
  deleteSkill(agent: string, id: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/agents/${agent}/skills/${id}`)); }
  herdrStatus(id: string): Observable<HerdrStatus> { return this.req(this.http.get<HerdrStatus>(`${this.base}/agents/${id}/herdr/status`)); }
  herdrPrompt(id: string, prompt: string): Observable<{ content: string }> {
    return this.req(this.http.post<{ content: string }>(`${this.base}/agents/${id}/herdr/prompt`, { prompt }));
  }
  herdrPrepare(id: string, body: { credential?: string; model?: string; ttl?: string }): Observable<HerdrPrepareResult> {
    return this.req(this.http.post<HerdrPrepareResult>(`${this.base}/agents/${id}/herdr/prepare`, body));
  }
  enableDeepSeek(id: string, body: { credential: string; model: string; ttl: string }): Observable<{ ok: boolean; provider: string; model: string; session_id: string; expires_at: string; config: string }> {
    return this.req(this.http.post<{ ok: boolean; provider: string; model: string; session_id: string; expires_at: string; config: string }>(`${this.base}/agents/${id}/provider/deepseek`, body));
  }
  enableClaudeOpenAI(id: string, body: { credential: string; model: string; ttl: string }): Observable<{ ok: boolean; provider: string; model: string; session_id: string; expires_at: string; config: string }> {
    return this.req(this.http.post<{ ok: boolean; provider: string; model: string; session_id: string; expires_at: string; config: string }>(`${this.base}/agents/${id}/provider/claude`, body));
  }
  enableLocalProvider(id: string, body: { base_url: string; model: string; name?: string }): Observable<{ ok: boolean; provider: string; model: string; config: string }> {
    return this.req(this.http.post<{ ok: boolean; provider: string; model: string; config: string }>(`${this.base}/agents/${id}/provider/local`, body));
  }
  getInstructions(id: string): Observable<{ content: string }> {
    return this.req(this.http.get<{ content: string }>(`${this.base}/agents/${id}/instructions`));
  }
  setInstructions(id: string, content: string): Observable<{ ok: boolean; bytes: number }> {
    return this.req(this.http.put<{ ok: boolean; bytes: number }>(`${this.base}/agents/${id}/instructions`, { content }));
  }
  usage(): Observable<AgentUsage[]> { return this.req(this.http.get<AgentUsage[]>(`${this.base}/usage`)); }
  credentialStatus(): Observable<CredentialStatus> { return this.req(this.http.get<CredentialStatus>(`${this.base}/credentials/status`)); }
  oauthStart(provider: string, credential: string): Observable<{ authorize_url: string; state: string }> {
    return this.req(this.http.get<{ authorize_url: string; state: string }>(`${this.base}/oauth/${provider}/start?credential=${encodeURIComponent(credential)}`));
  }
  credentialSecrets(): Observable<CredentialSecret[]> { return this.req(this.http.get<CredentialSecret[]>(`${this.base}/credentials/secrets`)); }
  putCredentialSecret(name: string, provider: string, value: string): Observable<unknown> {
    return this.req(this.http.put(`${this.base}/credentials/secrets/${encodeURIComponent(name)}`, { provider, value }));
  }
  deleteCredentialSecret(name: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/credentials/secrets/${encodeURIComponent(name)}`));
  }
  credentialGrants(agent = ''): Observable<CredentialGrant[]> {
    return this.req(this.http.get<CredentialGrant[]>(`${this.base}/credentials/grants${agent ? `?agent=${encodeURIComponent(agent)}` : ''}`));
  }
  addCredentialGrant(g: Partial<CredentialGrant>): Observable<CredentialGrant> {
    return this.req(this.http.post<CredentialGrant>(`${this.base}/credentials/grants`, g));
  }
  deleteCredentialGrant(id: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/credentials/grants/${encodeURIComponent(id)}`));
  }
  credentialSessions(agent = ''): Observable<CredentialSession[]> {
    return this.req(this.http.get<CredentialSession[]>(`${this.base}/credentials/sessions${agent ? `?agent=${encodeURIComponent(agent)}` : ''}`));
  }
  mintCredentialSession(body: { agent: string; credential: string; ttl: string; grant_id?: string }): Observable<CredentialMint> {
    return this.req(this.http.post<CredentialMint>(`${this.base}/credentials/sessions`, body));
  }
  revokeCredentialSession(id: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/credentials/sessions/${encodeURIComponent(id)}`));
  }
  credentialRequests(): Observable<import('./models').BrokerRequestEntry[]> {
    return this.req(this.http.get<import('./models').BrokerRequestEntry[]>(`${this.base}/credentials/requests`));
  }
  ragStatus(): Observable<any> { return this.req(this.http.get<any>(`${this.base}/rag/status`)); }
  ragCollections(): Observable<any[]> { return this.req(this.http.get<any[]>(`${this.base}/rag/collections`)); }
  ragCreateCollection(body: { name: string; backend?: string; description?: string; embedding_model?: string }): Observable<any> {
    return this.req(this.http.post<any>(`${this.base}/rag/collections`, body));
  }
  ragDeleteCollection(name: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/rag/collections/${encodeURIComponent(name)}`)); }
  ragSources(name: string): Observable<any[]> { return this.req(this.http.get<any[]>(`${this.base}/rag/collections/${encodeURIComponent(name)}/sources`)); }
  ragAddSource(name: string, body: { name?: string; path: string; include?: string; exclude?: string; trust?: string }): Observable<any> {
    return this.req(this.http.post<any>(`${this.base}/rag/collections/${encodeURIComponent(name)}/sources`, body));
  }
  ragDeleteSource(name: string, source: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/rag/collections/${encodeURIComponent(name)}/sources/${encodeURIComponent(source)}`));
  }
  ragDocuments(name: string): Observable<any[]> { return this.req(this.http.get<any[]>(`${this.base}/rag/collections/${encodeURIComponent(name)}/documents`)); }
  ragDeleteDocument(name: string, path: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/rag/collections/${encodeURIComponent(name)}/documents?path=${encodeURIComponent(path)}&confirm=true`));
  }
  ragStartIndex(name: string): Observable<any> { return this.req(this.http.post<any>(`${this.base}/rag/collections/${encodeURIComponent(name)}/index`, {})); }
  ragJobs(): Observable<any[]> { return this.req(this.http.get<any[]>(`${this.base}/rag/jobs`)); }
  ragSearch(name: string, body: { query: string; top?: number; mode?: string; agent_id?: string }): Observable<{ query: string; mode: string; results: any[] }> {
    return this.req(this.http.post<{ query: string; mode: string; results: any[] }>(`${this.base}/rag/collections/${encodeURIComponent(name)}/search`, body));
  }
  ragContext(name: string, body: { query: string; top?: number; mode?: string; max_chars?: number; agent_id?: string }): Observable<{ query: string; mode: string; text: string; results: any[] }> {
    return this.req(this.http.post<{ query: string; mode: string; text: string; results: any[] }>(`${this.base}/rag/collections/${encodeURIComponent(name)}/context`, body));
  }
  ragListGrants(name: string): Observable<any[]> { return this.req(this.http.get<any[]>(`${this.base}/rag/collections/${encodeURIComponent(name)}/grants`)); }
  ragAddGrant(name: string, body: { agent_id?: string; workspace?: string; permission?: string }): Observable<any> {
    return this.req(this.http.post<any>(`${this.base}/rag/collections/${encodeURIComponent(name)}/grants`, body));
  }
  ragRevokeGrant(name: string, target: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/rag/collections/${encodeURIComponent(name)}/grants/${encodeURIComponent(target)}`));
  }
  getSkillCatalog(): Observable<SkillCatalog> { return this.req(this.http.get<SkillCatalog>(`${this.base}/skills/catalog`)); }
  installCatalogSkill(repo: string, path: string, ref: string): Observable<SkillCatalogEntry> { return this.req(this.http.post<SkillCatalogEntry>(`${this.base}/skills/install`, { repo, path, ref })); }
  deleteCatalogSkill(name: string): Observable<unknown> { return this.req(this.http.delete(`${this.base}/skills/${encodeURIComponent(name)}`)); }
  listDirs(path = ''): Observable<DirListing> {
    return this.req(this.http.get<DirListing>(`${this.base}/fs/dirs${path ? `?path=${encodeURIComponent(path)}` : ''}`));
  }
  registerMemory(path: string): Observable<MemoryInfo> {
    return this.req(this.http.post<MemoryInfo>(`${this.base}/memories`, { path }));
  }
  snapshots(id: string): Observable<MemorySnapshot[]> {
    return this.req(this.http.get<MemorySnapshot[]>(`${this.base}/agents/${id}/memory/snapshots`));
  }
  snapshot(id: string): Observable<MemorySnapshot> {
    return this.req(this.http.post<MemorySnapshot>(`${this.base}/agents/${id}/memory/snapshot`, {}));
  }
  restoreSnapshot(id: string, name: string): Observable<unknown> {
    return this.req(this.http.post(`${this.base}/agents/${id}/memory/restore`, { snapshot: name }));
  }
  deleteSnapshot(id: string, name: string): Observable<unknown> {
    return this.req(this.http.delete(`${this.base}/agents/${id}/memory/snapshots/${encodeURIComponent(name)}`));
  }
  attachMemory(id: string, memoryId: string): Observable<MemoryInfo> {
    return this.req(this.http.post<MemoryInfo>(`${this.base}/agents/${id}/memory/attach`, { memory_id: memoryId }));
  }
  detachMemory(id: string): Observable<MemoryInfo> {
    return this.req(this.http.post<MemoryInfo>(`${this.base}/agents/${id}/memory/detach`, {}));
  }
}
