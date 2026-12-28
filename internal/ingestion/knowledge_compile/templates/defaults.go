// Package templates contains the read-only templates shipped with the server.
// Only document templates belong here. In particular, session_graph and
// session_essence also claim knowledge_graph in their config.
package templates

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
	"hanhai-mingwei/internal/entity"
)

//go:embed wiki.yaml tree.yaml page_index.yaml knowledge_graph.yaml mind_map.yaml
var files embed.FS

// IDs belong to one team, fit the existing 32-character columns, and never
// overlap generated hexadecimal row IDs. No account or model is baked in.
const prefix = "kc1_"

func ID(team, kind string) string {
	if strings.TrimSpace(team) == "" || !entity.ValidCompileKind(kind) {
		return ""
	}
	digest := sha256.Sum256([]byte(team + "\x00" + kind))
	return fmt.Sprintf("%s%x", prefix, digest[:14])
}

type definition struct {
	Kind   string         `yaml:"kind"`
	Name   string         `yaml:"display_name"`
	Config entity.JSONMap `yaml:"config"`
}

var catalog = sync.OnceValues(func() (map[string]definition, error) {
	out := make(map[string]definition, len(entity.CompileKinds))
	for _, kind := range entity.CompileKinds {
		source := kind
		if kind == entity.CompileKindGraph {
			source = "knowledge_graph"
		}
		raw, err := files.ReadFile(source + ".yaml")
		if err != nil {
			return nil, err
		}
		var d definition
		if err = yaml.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		if d.Kind != source || d.Config["kind"] != source || len(d.Config) < 2 || d.Name == "" {
			return nil, fmt.Errorf("invalid built-in template %s", kind)
		}
		out[kind] = d
	}
	return out, nil
})

// Resolve constructs a private copy with the same JSON types as a saved
// template. Components may mutate their own copy during execution.
func Resolve(team, id string) (*entity.CompilationTemplate, bool, error) {
	if !strings.HasPrefix(id, prefix) {
		return nil, false, nil
	}
	for _, kind := range entity.CompileKinds {
		if ID(team, kind) != id {
			continue
		}
		defs, err := catalog()
		if err != nil {
			return nil, true, err
		}
		d := defs[kind]
		raw, err := json.Marshal(d.Config)
		if err != nil {
			return nil, true, err
		}
		var config entity.JSONMap
		if err = json.Unmarshal(raw, &config); err != nil {
			return nil, true, err
		}
		valid := string(entity.StatusValid)
		return &entity.CompilationTemplate{ID: id, TenantID: &team, Name: d.Name, Kind: d.Kind, Config: config, IsBuiltin: true, Status: &valid}, true, nil
	}
	return nil, true, fmt.Errorf("unknown built-in template for this team")
}

// Defaults builds the same initial plan for the settings page and ingest.
// A previously saved plan, even a partial one, takes precedence as a whole.
func Defaults(team string) (*entity.TenantKnowledgeCompileDefault, error) {
	if strings.TrimSpace(team) == "" {
		return nil, fmt.Errorf("missing template team")
	}
	if _, err := catalog(); err != nil {
		return nil, err
	}
	slots := make(map[string]entity.CompileDefaultSlot, len(entity.CompileKinds))
	for _, kind := range entity.CompileKinds {
		slots[kind] = entity.CompileDefaultSlot{TemplateID: ID(team, kind)}
	}
	raw, err := json.Marshal(slots)
	if err != nil {
		return nil, err
	}
	return &entity.TenantKnowledgeCompileDefault{TenantID: team, PlanRevision: 1, Defaults: string(raw)}, nil
}
