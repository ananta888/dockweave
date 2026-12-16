package agentconfig

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/ananta888/dockweave/internal/model"
)

// Hermes Agent (Nous Research) keeps its settings in ~/.hermes/config.yaml.
// DockWeave owns only the "mcp_servers" section, like the "mcp" section of
// opencode.json; every other key, and the comments Hermes' setup writes, are
// preserved by editing the YAML node tree instead of re-encoding a map.

const hermesMCPKey = "mcp_servers"

func writeHermes(memDir string, mcps []*model.AgentMCP) error {
	path := filepath.Join(memDir, ".hermes", "config.yaml")
	servers := map[string]any{}
	for _, m := range mcps {
		if !m.Enabled {
			continue
		}
		if m.Transport == model.MCPStdio {
			servers[m.Name] = map[string]any{"command": m.Command, "args": nonNilArgs(m.Args)}
		} else {
			servers[m.Name] = map[string]any{"url": m.URL}
		}
	}

	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if len(servers) == 0 {
			// Nothing to manage: leave the first-run config to `hermes setup`.
			return nil
		}
		raw = nil
	} else if err != nil {
		return fmt.Errorf("read hermes config: %w", err)
	}

	var doc yaml.Node
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level is not a mapping", path)
	}
	existingServers := map[string]any{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == hermesMCPKey {
			_ = root.Content[i+1].Decode(&existingServers)
			break
		}
	}
	mergedServers := mergeManagedMCP(memDir, existingServers, servers)

	var value yaml.Node
	if err := value.Encode(mergedServers); err != nil {
		return fmt.Errorf("encode hermes mcp_servers: %w", err)
	}
	replaced := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == hermesMCPKey {
			if len(mergedServers) == 0 {
				root.Content = append(root.Content[:i], root.Content[i+2:]...)
			} else {
				root.Content[i+1] = &value
			}
			replaced = true
			break
		}
	}
	if !replaced {
		if len(mergedServers) == 0 {
			return nil
		}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: hermesMCPKey}, &value)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	_ = enc.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create hermes config dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write hermes config: %w", err)
	}
	return os.Rename(tmp, path)
}

func nonNilArgs(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

// mcpFromHermesYAML reads the mcp_servers section of a Hermes config.yaml.
func mcpFromHermesYAML(path string) []*model.AgentTypeMCP {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var root map[string]any
	if err := yaml.Unmarshal(b, &root); err != nil {
		return nil
	}
	servers, _ := root[hermesMCPKey].(map[string]any)
	return mcpFromMap(servers)
}

// SetHermesModel points Hermes Agent at an OpenAI-compatible server: it
// replaces only the top-level "model" section of ~/.hermes/config.yaml
// (provider custom, base_url, default model) and keeps everything else.
func SetHermesModel(memDir string, uid, gid int, baseURL, modelName string) error {
	path := filepath.Join(memDir, ".hermes", "config.yaml")
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read hermes config: %w", err)
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level is not a mapping", path)
	}
	var value yaml.Node
	if err := value.Encode(map[string]any{"provider": "custom", "base_url": baseURL, "default": modelName}); err != nil {
		return fmt.Errorf("encode hermes model: %w", err)
	}
	replaced := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "model" {
			root.Content[i+1] = &value
			replaced = true
			break
		}
	}
	if !replaced {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "model"}, &value)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	_ = enc.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create hermes config dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write hermes config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace hermes config: %w", err)
	}
	_ = os.Chown(filepath.Dir(path), uid, gid)
	_ = os.Chown(path, uid, gid)
	return nil
}
