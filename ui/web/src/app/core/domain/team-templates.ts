// Team templates for Paperclip teams on DockWeave (web UI "Teams").
// A template describes roles; the team builder turns every role into a
// DockWeave agent (harness, model provider, workspace access, MCP servers,
// skills) plus a Paperclip process agent with role, title and reporting line.
// No credentials live here: providers are activated through the broker.

export type PaperclipRole =
  'ceo' | 'cto' | 'cmo' | 'cfo' | 'security' | 'engineer' | 'designer' | 'pm' | 'qa' | 'devops' | 'researcher' | 'general';

/** How the role's agent runs. */
export type HarnessKind = 'opencode' | 'codex-herdr' | 'claude';

/** Model provider of an opencode role (codex-herdr always uses the ChatGPT broker credential). */
export type ProviderKind = 'deepseek' | 'inkling' | 'none';

export type WorkspaceAccess = 'rw' | 'ro' | 'none';

export interface TeamRole {
  /** Agent name suffix and role key in the lead's roles file (lowercase). */
  key: string;
  /** Paperclip agent name. */
  name: string;
  title: string;
  paperclipRole: PaperclipRole;
  /** The lead orchestrates: splits goals into child issues for the other roles. */
  lead?: boolean;
  harness: HarnessKind;
  provider: ProviderKind;
  workspace: WorkspaceAccess;
  /** Keys of MCP_CATALOG. */
  mcp: string[];
  timeoutSec?: number;
  /** Short description of what the role does (Paperclip capabilities). */
  capabilities: string;
}

export interface TeamTemplate {
  id: string;
  name: string;
  description: string;
  orgUnit: string;
  roles: TeamRole[];
}

export interface HarnessPreset {
  label: string;
  type: string;
  image: string;
  runtime: 'docker' | 'herdr';
  /** Container command, as in the regular create dialog (app.ts). */
  command: string[];
  /** Providers the harness can use; the first one is the default. */
  providers: ProviderKind[];
  note?: string;
}

export const HARNESS_PRESETS: Record<HarnessKind, HarnessPreset> = {
  'opencode': {
    label: 'opencode (Docker)', type: 'opencode', image: 'node:22-bookworm', runtime: 'docker',
    command: ['sh', '-c', 'exec "$HOME/.dockweave/opencode-native.sh"'],
    providers: ['deepseek', 'inkling', 'none'],
  },
  'codex-herdr': {
    label: 'codex über herdr', type: 'codex', image: 'dockweave/herdr-agent', runtime: 'herdr',
    command: ['codex', '--dangerously-bypass-approvals-and-sandbox'], providers: ['none'],
    note: 'ChatGPT-Zugang über den Broker (codex-main), herdr-Pane wie herdr-codex',
  },
  'claude': {
    label: 'Claude Code (Docker)', type: 'claude', image: 'node:22-bookworm', runtime: 'docker',
    command: ['sh', '-c', 'npm install -g --prefix "$HOME/.local" @anthropic-ai/claude-code && exec "$HOME/.local/bin/claude" --dangerously-skip-permissions'],
    providers: ['none'], note: 'Anmeldung einmal im Terminal des Agenten (claude login)',
  },
};

export const PROVIDER_LABELS: Record<ProviderKind, string> = {
  deepseek: 'DeepSeek (Broker)',
  inkling: 'Inkling lokal',
  none: '–',
};

export interface MCPCatalogEntry {
  label: string;
  description: string;
  transport: 'stdio' | 'http';
  command?: string;
  args?: string[];
  url?: string;
  /** A skill folder from the checkout the entry needs (key of /paperclip/config skill_sources). */
  skill?: string;
}

/** Inkling server of deployments/llama-decision (Docker bridge, not the LAN). */
export const LOCAL_MODEL = { baseUrl: 'http://172.17.0.1:8085/v1', model: 'inkling-2-mini-agent', name: 'Inkling 2 Mini (lokal)' };

export const MCP_CATALOG: Record<string, MCPCatalogEntry> = {
  'decision': {
    label: 'Decision (Text + Vision)', transport: 'stdio', skill: 'decision-mcp',
    description: 'Klassifizieren/Bewerten mit Konfidenz pro Feld über den lokalen Decision-Server',
  },
  'sequential-thinking': {
    label: 'Sequential Thinking', transport: 'stdio', command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-sequential-thinking'],
    description: 'Strukturiertes schrittweises Planen',
  },
  'memory': {
    label: 'Memory-Graph', transport: 'stdio', command: 'npx', args: ['-y', '@modelcontextprotocol/server-memory'],
    description: 'Wissensgraph im eigenen /memory des Agenten',
  },
  'context7': {
    label: 'Context7 (Library-Doku)', transport: 'stdio', command: 'npx', args: ['-y', '@upstash/context7-mcp'],
    description: 'Aktuelle Doku und Beispiele zu Bibliotheken',
  },
  'n8n': {
    label: 'n8n-mcp', transport: 'stdio', command: 'npx', args: ['-y', 'n8n-mcp'],
    description: 'n8n-Nodes, Workflows validieren und bauen',
  },
  'n8n-docs': {
    label: 'n8n-Doku (kapa)', transport: 'http', url: 'https://n8n.mcp.kapa.ai',
    description: 'Semantische Suche in der n8n-Dokumentation',
  },
  'openai-docs': {
    label: 'OpenAI-Developer-Doku', transport: 'http', url: 'https://developers.openai.com/mcp',
    description: 'OpenAI-API-Dokumentation',
  },
};

/** Container path of a skill folder for a harness type (matches agentconfig.writeSkills). */
export function skillDir(agentType: string, skill: string): string {
  switch (agentType) {
    case 'opencode': return `/memory/.config/opencode/skills/${skill}`;
    case 'claude': return `/memory/.claude/skills/${skill}`;
    case 'codex': return `/memory/.codex/skills/${skill}`;
    case 'hermes': return `/memory/.hermes/skills/${skill}`;
    case 'gemini': case 'antigravity': return `/memory/.gemini/skills/${skill}`;
    default: return `/memory/.dockweave/skills/${skill}`;
  }
}

const ds = (r: Omit<TeamRole, 'harness' | 'provider'>): TeamRole => ({ ...r, harness: 'opencode', provider: 'deepseek' });
const local = (r: Omit<TeamRole, 'harness' | 'provider'>): TeamRole => ({ ...r, harness: 'opencode', provider: 'inkling' });
const herdr = (r: Omit<TeamRole, 'harness' | 'provider'>): TeamRole => ({ ...r, harness: 'codex-herdr', provider: 'none' });

const LEAD_MCP = ['sequential-thinking', 'memory'];
const DEV_MCP = ['context7'];
const QA_MCP = ['decision'];

export const TEAM_TEMPLATES: TeamTemplate[] = [
  {
    id: 'dockweave-engineering',
    name: 'DockWeave Engineering (dein Team)',
    description: 'Wie die bestehende Company: Lead orchestriert Backend, Frontend, Reviewer und Platform (codex über herdr).',
    orgUnit: 'Engineering',
    roles: [
      ds({ key: 'lead', name: 'Lead', title: 'Lead / Architect', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Zerlegt Goals in Child-Issues, plant Architektur, entscheidet bei Blockaden.' }),
      ds({ key: 'backend', name: 'Backend', title: 'Backend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'Go/Server-Code, APIs, Persistenz, Tests.' }),
      ds({ key: 'frontend', name: 'Frontend', title: 'Frontend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'Angular-UI, Komponenten, E2E-Tests.' }),
      ds({ key: 'reviewer', name: 'Reviewer', title: 'Reviewer / QA', paperclipRole: 'qa', workspace: 'ro', mcp: QA_MCP, timeoutSec: 900, capabilities: 'Prüft Build, Tests und Code der anderen Rollen.' }),
      herdr({ key: 'platform', name: 'Platform', title: 'Platform / DevOps', paperclipRole: 'devops', workspace: 'rw', mcp: DEV_MCP, timeoutSec: 900, capabilities: 'CI, Deployment, systemd, Docker.' }),
    ],
  },
  {
    id: 'trio',
    name: 'Kleines Team (3)',
    description: 'Lead (codex über herdr) plant und baut mit, ein Developer setzt um, ein Reviewer prüft.',
    orgUnit: 'Engineering',
    roles: [
      herdr({ key: 'lead', name: 'Lead', title: 'Lead / Fullstack', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Plant, zerlegt und übernimmt schwierige Teile selbst.' }),
      ds({ key: 'developer', name: 'Developer', title: 'Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'Setzt Child-Issues um, schreibt Tests.' }),
      ds({ key: 'reviewer', name: 'Reviewer', title: 'Reviewer / QA', paperclipRole: 'qa', workspace: 'ro', mcp: QA_MCP, timeoutSec: 900, capabilities: 'Code-Review, Tests, Abnahme.' }),
    ],
  },
  {
    id: 'local-inkling',
    name: 'Lokales Team mit Inkling (3)',
    description: 'Ohne Cloud-Kosten: alle Rollen auf dem lokalen Inkling-Server, mit Decision-MCP für Bewertungen und Bilder.',
    orgUnit: 'Lokal',
    roles: [
      local({ key: 'lead', name: 'Lead', title: 'Lead', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: ['decision', 'sequential-thinking'], timeoutSec: 900, capabilities: 'Plant und verteilt Aufgaben, priorisiert per Decision-Tool.' }),
      local({ key: 'developer', name: 'Developer', title: 'Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: ['decision'], timeoutSec: 900, capabilities: 'Setzt um und testet.' }),
      local({ key: 'reviewer', name: 'Reviewer', title: 'Reviewer / QA', paperclipRole: 'qa', workspace: 'ro', mcp: ['decision'], timeoutSec: 900, capabilities: 'Prüft und bewertet Ergebnisse mit Konfidenz.' }),
    ],
  },
  {
    id: 'research-docs',
    name: 'Recherche & Doku (4)',
    description: 'Recherche, Schreiben und Faktencheck, z. B. für Handbücher, Konzepte oder Lernmaterial.',
    orgUnit: 'Content',
    roles: [
      ds({ key: 'lead', name: 'Editor', title: 'Lead Editor', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Gliedert Themen, verteilt Kapitel, nimmt ab.' }),
      ds({ key: 'researcher', name: 'Researcher', title: 'Researcher', paperclipRole: 'researcher', workspace: 'ro', mcp: ['context7', 'openai-docs', 'memory'], capabilities: 'Sammelt Quellen und Fakten, fasst zusammen.' }),
      ds({ key: 'writer', name: 'Writer', title: 'Technical Writer', paperclipRole: 'general', workspace: 'rw', mcp: ['context7'], capabilities: 'Schreibt Doku zweisprachig (DE/EN).' }),
      ds({ key: 'factcheck', name: 'Fact-Checker', title: 'Fact-Checker', paperclipRole: 'qa', workspace: 'ro', mcp: ['decision'], capabilities: 'Prüft Aussagen gegen Quellen, bewertet mit Konfidenz.' }),
    ],
  },
  {
    id: 'automation-n8n',
    name: 'Automation mit n8n (4)',
    description: 'Workflows mit n8n planen, bauen und testen; Integrationen per Code ergänzen.',
    orgUnit: 'Automation',
    roles: [
      ds({ key: 'lead', name: 'Lead', title: 'Automation Lead', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Zerlegt Prozesse in Workflows und Integrationen.' }),
      ds({ key: 'workflows', name: 'Workflow Builder', title: 'n8n Workflow Builder', paperclipRole: 'engineer', workspace: 'rw', mcp: ['n8n', 'n8n-docs'], capabilities: 'Baut und validiert n8n-Workflows.' }),
      ds({ key: 'integrations', name: 'Integrations', title: 'Integrations Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: ['context7'], capabilities: 'APIs, Webhooks und Code-Nodes.' }),
      ds({ key: 'qa', name: 'QA', title: 'Workflow QA', paperclipRole: 'qa', workspace: 'ro', mcp: ['decision', 'n8n'], capabilities: 'Testet Workflows, prüft Fehlerpfade.' }),
    ],
  },
  {
    id: 'security-audit',
    name: 'Security-Audit (4)',
    description: 'Audit mit Lesezugriff; nur der Fixer ändert Code.',
    orgUnit: 'Security',
    roles: [
      ds({ key: 'lead', name: 'Lead', title: 'Security Lead', paperclipRole: 'ceo', lead: true, workspace: 'ro', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Plant das Audit, priorisiert Befunde.' }),
      ds({ key: 'auditor', name: 'Auditor', title: 'Security Auditor', paperclipRole: 'security', workspace: 'ro', mcp: ['decision', 'context7'], timeoutSec: 900, capabilities: 'Sucht Schwachstellen, bewertet Schwere mit Konfidenz.' }),
      ds({ key: 'deps', name: 'Dependencies', title: 'Dependency Reviewer', paperclipRole: 'security', workspace: 'ro', mcp: ['context7'], capabilities: 'Prüft Abhängigkeiten, Versionen, Lizenzen.' }),
      ds({ key: 'fixer', name: 'Fixer', title: 'Security Engineer', paperclipRole: 'engineer', workspace: 'rw', mcp: ['context7'], capabilities: 'Behebt bestätigte Befunde mit Tests.' }),
    ],
  },
  {
    id: 'data-ml',
    name: 'Data & ML (5)',
    description: 'Datenpipelines, Modelle und Auswertungen.',
    orgUnit: 'Data',
    roles: [
      ds({ key: 'lead', name: 'Lead', title: 'Data Lead', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Plant Datenprodukte und Experimente.' }),
      ds({ key: 'dataeng', name: 'Data Engineer', title: 'Data Engineer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'Pipelines, ETL, Datenqualität.' }),
      herdr({ key: 'ml', name: 'ML Engineer', title: 'ML Engineer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, timeoutSec: 900, capabilities: 'Modelle trainieren, evaluieren, ausliefern.' }),
      ds({ key: 'analyst', name: 'Analyst', title: 'Data Analyst', paperclipRole: 'researcher', workspace: 'ro', mcp: ['decision', 'memory'], capabilities: 'Auswertungen, Kennzahlen, Klassifikation.' }),
      ds({ key: 'reviewer', name: 'Reviewer', title: 'Reviewer / QA', paperclipRole: 'qa', workspace: 'ro', mcp: QA_MCP, timeoutSec: 900, capabilities: 'Prüft Code, Daten und Ergebnisse.' }),
    ],
  },
  {
    id: 'web-product',
    name: 'Web-Produkt (6)',
    description: 'Produktteam mit PM, Tech Lead, Frontend, Backend, QA und DevOps.',
    orgUnit: 'Product',
    roles: [
      ds({ key: 'lead', name: 'Tech Lead', title: 'Tech Lead / Architect', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 600, capabilities: 'Architektur, Zerlegung, technische Entscheidungen.' }),
      ds({ key: 'pm', name: 'PM', title: 'Product Manager', paperclipRole: 'pm', workspace: 'ro', mcp: ['decision', 'memory'], capabilities: 'Anforderungen, Akzeptanzkriterien, Priorisierung.' }),
      ds({ key: 'frontend', name: 'Frontend', title: 'Frontend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'UI, Komponenten, Barrierefreiheit.' }),
      ds({ key: 'backend', name: 'Backend', title: 'Backend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'APIs, Datenmodell, Tests.' }),
      ds({ key: 'qa', name: 'QA', title: 'QA Engineer', paperclipRole: 'qa', workspace: 'ro', mcp: QA_MCP, timeoutSec: 900, capabilities: 'Tests, Abnahme, Regressionen.' }),
      herdr({ key: 'devops', name: 'DevOps', title: 'DevOps', paperclipRole: 'devops', workspace: 'rw', mcp: DEV_MCP, timeoutSec: 900, capabilities: 'CI/CD, Deployment, Betrieb.' }),
    ],
  },
  {
    id: 'enterprise',
    name: 'Großes Team (10)',
    description: 'CTO-geführt mit PM, Architekt, je zwei Frontend- und Backend-Entwicklern, QA, Security und DevOps.',
    orgUnit: 'Engineering',
    roles: [
      herdr({ key: 'lead', name: 'CTO', title: 'CTO', paperclipRole: 'ceo', lead: true, workspace: 'rw', mcp: LEAD_MCP, timeoutSec: 900, capabilities: 'Gesamtplanung, Zerlegung, Eskalationen.' }),
      ds({ key: 'pm', name: 'PM', title: 'Product Manager', paperclipRole: 'pm', workspace: 'ro', mcp: ['decision', 'memory'], capabilities: 'Anforderungen und Priorisierung.' }),
      ds({ key: 'architect', name: 'Architect', title: 'Software Architect', paperclipRole: 'cto', workspace: 'rw', mcp: ['sequential-thinking', 'context7'], timeoutSec: 600, capabilities: 'Architektur, Schnittstellen, ADRs.' }),
      ds({ key: 'frontend1', name: 'Frontend 1', title: 'Frontend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'UI-Features.' }),
      ds({ key: 'frontend2', name: 'Frontend 2', title: 'Frontend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'UI-Features und Tests.' }),
      ds({ key: 'backend1', name: 'Backend 1', title: 'Backend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'APIs und Services.' }),
      ds({ key: 'backend2', name: 'Backend 2', title: 'Backend Developer', paperclipRole: 'engineer', workspace: 'rw', mcp: DEV_MCP, capabilities: 'Persistenz und Integrationen.' }),
      ds({ key: 'qa', name: 'QA', title: 'QA Engineer', paperclipRole: 'qa', workspace: 'ro', mcp: QA_MCP, timeoutSec: 900, capabilities: 'Tests und Abnahme.' }),
      ds({ key: 'security', name: 'Security', title: 'Security Engineer', paperclipRole: 'security', workspace: 'ro', mcp: ['decision', 'context7'], timeoutSec: 900, capabilities: 'Sicherheitsreviews.' }),
      herdr({ key: 'devops', name: 'DevOps', title: 'DevOps', paperclipRole: 'devops', workspace: 'rw', mcp: DEV_MCP, timeoutSec: 900, capabilities: 'CI/CD und Betrieb.' }),
    ],
  },
];
