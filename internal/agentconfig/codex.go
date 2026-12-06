package agentconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ananta888/dockweave/internal/model"
)

// Codex reads MCP servers from ~/.codex/config.toml ([mcp_servers.<name>]).
// The file also holds the model provider (written by herdr/prepare or the
// user), so DockWeave owns only a marked block at its end and leaves the rest
// untouched.
const (
	codexBlockStart = "# >>> dockweave mcp (managed, do not edit) >>>"
	codexBlockEnd   = "# <<< dockweave mcp <<<"
)

var tomlBareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlKey(s string) string {
	if tomlBareKey.MatchString(s) {
		return s
	}
	return tomlString(s)
}

// CodexMCPBlock renders the managed block for the enabled MCP servers (empty
// when there are none).
func CodexMCPBlock(mcps []*model.AgentMCP) string {
	var enabled []*model.AgentMCP
	for _, m := range mcps {
		if m.Enabled {
			enabled = append(enabled, m)
		}
	}
	if len(enabled) == 0 {
		return ""
	}
	sort.Slice(enabled, func(i, j int) bool { return enabled[i].Name < enabled[j].Name })
	var b strings.Builder
	b.WriteString(codexBlockStart + "\n")
	for _, m := range enabled {
		fmt.Fprintf(&b, "\n[mcp_servers.%s]\n", tomlKey(m.Name))
		if m.Transport == model.MCPStdio {
			fmt.Fprintf(&b, "command = %s\n", tomlString(m.Command))
			args := make([]string, len(m.Args))
			for i, a := range m.Args {
				args[i] = tomlString(a)
			}
			fmt.Fprintf(&b, "args = [%s]\n", strings.Join(args, ", "))
		} else {
			fmt.Fprintf(&b, "url = %s\n", tomlString(m.URL))
		}
	}
	b.WriteString("\n" + codexBlockEnd + "\n")
	return b.String()
}

// SplitCodexConfig separates a config.toml into the user/provider part and
// the DockWeave block.
func SplitCodexConfig(content string) (rest, block string) {
	i := strings.Index(content, codexBlockStart)
	if i < 0 {
		return content, ""
	}
	j := strings.Index(content[i:], codexBlockEnd)
	if j < 0 {
		return content[:i], content[i:]
	}
	end := i + j + len(codexBlockEnd)
	if end < len(content) && content[end] == '\n' {
		end++
	}
	rest = strings.TrimRight(content[:i], "\n")
	if tail := strings.TrimLeft(content[end:], "\n"); tail != "" {
		rest += "\n\n" + tail
	}
	if rest != "" && !strings.HasSuffix(rest, "\n") {
		rest += "\n"
	}
	return rest, content[i:end]
}

// JoinCodexConfig appends the managed block to the rest of the file.
func JoinCodexConfig(rest, block string) string {
	rest = strings.TrimRight(rest, "\n")
	if block == "" {
		if rest == "" {
			return ""
		}
		return rest + "\n"
	}
	if rest == "" {
		return block
	}
	return rest + "\n\n" + block
}

func writeCodex(memDir string, uid, gid int, mcps []*model.AgentMCP) error {
	path := filepath.Join(memDir, ".codex", "config.toml")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read codex config: %w", err)
	}
	rest, _ := SplitCodexConfig(string(raw))
	out := JoinCodexConfig(rest, CodexMCPBlock(mcps))
	if out == string(raw) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create codex config dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		return fmt.Errorf("write codex config: %w", err)
	}
	_ = os.Chown(filepath.Dir(path), uid, gid)
	_ = os.Chown(path, uid, gid)
	return nil
}
