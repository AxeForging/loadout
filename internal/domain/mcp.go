package domain

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// MCP transport values.
const (
	MCPTransportStdio = "stdio"
	MCPTransportHTTP  = "http"
	MCPTransportSSE   = "sse"
)

// MCP scope values.
const (
	MCPScopeUser    = "user"
	MCPScopeProject = "project"
)

// MCPSpec is the canonical MCP server definition (mcps/<name>/mcp.yaml).
type MCPSpec struct {
	// Transport is stdio (local command), http or sse (remote URL).
	Transport string            `yaml:"transport,omitempty"`
	Command   string            `yaml:"command,omitempty"`
	Args      []string          `yaml:"args,omitempty"`
	Env       map[string]string `yaml:"env,omitempty"`
	URL       string            `yaml:"url,omitempty"`
	Headers   map[string]string `yaml:"headers,omitempty"`
	// Scope is user (agent's global config) or project (per-repo config).
	Scope string `yaml:"scope,omitempty"`
}

var (
	secretKeyRe   = regexp.MustCompile(`(?i)(key|token|secret|password|authorization)`)
	placeholderRe = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
)

// ParseMCPSpec decodes an mcp.yaml document, applies defaults and validates
// it, including the no-literal-secrets rule (the store must stay shareable).
func ParseMCPSpec(raw []byte) (MCPSpec, error) {
	var m MCPSpec
	if err := UnmarshalYAML(raw, &m); err != nil {
		// Without the source lines the error could quote, which may hold a secret.
		return m, fmt.Errorf("parse mcp.yaml: %s", yaml.FormatError(err, false, false))
	}
	if m.Transport == "" {
		m.Transport = MCPTransportStdio
	}
	if m.Scope == "" {
		m.Scope = MCPScopeUser
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	return m, nil
}

func (m MCPSpec) validate() error {
	switch m.Transport {
	case MCPTransportStdio:
		if m.Command == "" {
			return fmt.Errorf("mcp.yaml: stdio transport requires command")
		}
		if m.URL != "" || len(m.Headers) > 0 {
			return fmt.Errorf("mcp.yaml: stdio transport does not take url or headers")
		}
	case MCPTransportHTTP, MCPTransportSSE:
		if m.URL == "" {
			return fmt.Errorf("mcp.yaml: %s transport requires url", m.Transport)
		}
		if m.Command != "" || len(m.Args) > 0 {
			return fmt.Errorf("mcp.yaml: %s transport does not take command or args", m.Transport)
		}
	default:
		return fmt.Errorf("mcp.yaml: unknown transport %q (stdio, http or sse)", m.Transport)
	}
	switch m.Scope {
	case MCPScopeUser, MCPScopeProject:
	default:
		return fmt.Errorf("mcp.yaml: unknown scope %q (user or project)", m.Scope)
	}
	if _, spots := m.scanSecrets(false); len(spots) > 0 {
		return literalSecretError(spots)
	}
	return nil
}

// checkSecretValue reports a literal under a secret-looking key: such a key may
// only carry ${VAR} references (plus a plain-word prefix such as "Bearer"),
// never a literal value — secrets must resolve from the environment at agent
// runtime, not live in the store.
func checkSecretValue(key, value string) bool {
	if !secretKeyRe.MatchString(key) || value == "" {
		return false
	}
	return !placeholderRe.MatchString(value) || !onlyWords(placeholderRe.ReplaceAllString(value, ""))
}

var (
	neededRe = regexp.MustCompile(`\$\{(?:env:)?([A-Za-z_]\w*)\}`)
	bareVar  = regexp.MustCompile(`\$([A-Za-z_]\w*)`)
)

// Needs lists the environment variables the server is filled from, sorted. One
// with a default (${NAME:-x}) isn't needed. A bare $NAME counts in env and
// headers; in a command line it may be a variable of its own shell.
func (m MCPSpec) Needs() []string {
	var out []string
	add := func(re *regexp.Regexp, text string) {
		for _, found := range re.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(out, found[1]) {
				out = append(out, found[1])
			}
		}
	}
	for _, text := range append([]string{m.Command, m.URL}, m.Args...) {
		add(neededRe, text)
	}
	for _, pairs := range []map[string]string{m.Env, m.Headers} {
		for _, text := range pairs {
			add(neededRe, text)
			add(bareVar, text)
		}
	}
	slices.Sort(out)
	return out
}

func isPlainWordRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == ' ', r == '\t':
		return true
	}
	return false
}

// MaskSecretValues returns a copy of the spec with literal secrets replaced by
// ${VAR} placeholders, plus the sorted placeholder names introduced. Used when
// adopting entries out of an agent's native config: the literal never enters
// the store (or even the API response) — the user exports the variable instead.
func (m MCPSpec) MaskSecretValues() (MCPSpec, []string) {
	masked, spots := m.scanSecrets(true)
	seen := map[string]bool{}
	var names []string
	for _, s := range spots {
		if !seen[s.name] {
			seen[s.name] = true
			names = append(names, s.name)
		}
	}
	sort.Strings(names)
	return masked, names
}

// placeholderVarName derives a valid ${VAR} name from an env/header key:
// uppercase, non-alphanumerics collapsed to underscores, leading digit guarded.
func placeholderVarName(key string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(key) {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	s := b.String()
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		s = "_" + s
	}
	return s
}

func literalSecretError(spots []secretSpot) error {
	places := make([]string, 0, len(spots))
	for _, s := range spots {
		places = append(places, fmt.Sprintf("%s (use ${%s})", s.place, s.name))
	}
	return fmt.Errorf(
		"mcp.yaml: what looks like a literal secret is in %s; use a ${VAR} placeholder so the value resolves from the environment and never enters the store (if it is no secret, the same works: set that variable to the value)",
		strings.Join(places, ", "))
}
