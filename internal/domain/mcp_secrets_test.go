package domain

import (
	"fmt"
	"strings"
	"testing"
)

// secret is made up; its marker shows whether any part of a value got out.
const secret = "Zq9LEAKpX2vLEAK7mT4LEAKwB8nLEAK5" // gitleaks:allow (made-up test value)

func specWith(field, value string) MCPSpec {
	m := MCPSpec{Transport: MCPTransportStdio, Command: "npx", Scope: MCPScopeUser}
	switch field {
	case "arg":
		m.Args = []string{"-y", "server", value}
	case "command":
		m.Command = value
	case "url":
		m.Transport, m.Command, m.URL = MCPTransportHTTP, "", value
	default:
		m.Env = map[string]string{field: value}
	}
	return m
}

func TestSecrets_AreRefusedAndMaskedWhereverTheyAre(t *testing.T) {
	for _, c := range []struct{ field, value, place, name string }{
		{"arg", "--token=" + secret, "argument 3", "TOKEN"},
		{"arg", "--api-key=" + secret, "argument 3", "API_KEY"},
		{"arg", "apiKey=" + secret, "argument 3", "APIKEY"},
		{"arg", "GITHUB_TOKEN=" + secret, "argument 3", "GITHUB_TOKEN"},
		{"arg", "Authorization: Bearer " + secret, "argument 3", "AUTHORIZATION"},
		{"arg", "X-Api-Key: Custom " + secret, "argument 3", "X_API_KEY"},
		{"arg", `{"db":{"password":"` + secret + `"}}`, "argument 3", "PASSWORD"},
		{"arg", "postgres://app:" + secret + "@db/x", "argument 3", "MCP_PASSWORD"},
		{"arg", "ghp_" + secret, "argument 3", "MCP_TOKEN"},
		{"arg", "exec server --token " + secret + " --verbose", "argument 3", "TOKEN"},
		{"arg", `{"password": "a b?` + secret + `"}`, "argument 3", "PASSWORD"},
		{"arg", "sh -c 'server --password \"a " + secret + "\"'", "argument 3", "PASSWORD"},
		{"arg", "SECRET='" + secret + "' server", "argument 3", "SECRET"},
		{"arg", "-----BEGIN OPENSSH PRIVATE KEY-----\n" + secret, "argument 3", "MCP_KEY"},
		{"command", "env API_KEY=" + secret + " server", "command", "API_KEY"},
		{"url", "https://user:" + secret + "@x.example/mcp", "url", "MCP_PASSWORD"},
		{"url", "https://" + secret + "@x.example/mcp", "url", "MCP_TOKEN"},
		{"url", "https://x.example/mcp?v=1&api_key=" + secret, "url", "API_KEY"},
		{"url", "https://x.example/mcp?tavilyApiKey=" + secret, "url", "TAVILYAPIKEY"},
		{"PGPASS", secret, `env "PGPASS"`, "PGPASS"},
		{"DB_PASS", "short", `env "DB_PASS"`, "DB_PASS"},
		{"MYSQL_PWD", secret, `env "MYSQL_PWD"`, "MYSQL_PWD"},
		{"DATABASE_URL", "postgres://app:" + secret + "@db/x", `env "DATABASE_URL"`, "DATABASE_URL_PASSWORD"},
		{"OTHER", "sk-" + secret, `env "OTHER"`, "OTHER_TOKEN"},
	} {
		t.Run(c.field+" "+strings.ReplaceAll(c.value, secret, "…"), func(t *testing.T) {
			spec := specWith(c.field, c.value)
			err := spec.validate()
			if err == nil {
				t.Fatal("accepted")
			}
			if msg := err.Error(); strings.Contains(msg, "LEAK") || !strings.Contains(msg, c.place) || !strings.Contains(msg, "${"+c.name+"}") {
				t.Errorf("error must name the place and the placeholder, never the value: %v", err)
			}
			masked, names := spec.MaskSecretValues()
			if s := fmt.Sprintf("%+v", masked); strings.Contains(s, "LEAK") || !strings.Contains(s, "${"+c.name+"}") {
				t.Errorf("masked = %s", s)
			}
			if len(names) != 1 || names[0] != c.name {
				t.Errorf("names = %v, want %s", names, c.name)
			}
			if err := masked.validate(); err != nil {
				t.Errorf("masked spec is refused: %v", err)
			}
		})
	}
}

func TestSecrets_AfterAFlag(t *testing.T) {
	spec := MCPSpec{
		Transport: MCPTransportStdio, Command: "npx", Scope: MCPScopeUser,
		Args: []string{"--token", secret, "--password", "/starts/with/a/slash", "--token", "other-" + secret},
	}
	if err := spec.validate(); err == nil || strings.Contains(err.Error(), "LEAK") || !strings.Contains(err.Error(), "argument 2 (after --token)") {
		t.Errorf("err = %v", err)
	}
	masked, names := spec.MaskSecretValues()
	if got := strings.Join(masked.Args, " "); got != "--token ${TOKEN} --password ${PASSWORD} --token ${TOKEN_2}" {
		t.Errorf("args = %s", got)
	}
	if strings.Join(names, " ") != "PASSWORD TOKEN TOKEN_2" {
		t.Errorf("names = %v", names)
	}
	if spec.Args[1] != secret {
		t.Error("the original was changed")
	}
}

// Ordinary definitions stay byte for byte as they are, also when adopting.
func TestSecrets_OrdinaryValuesAreLeftAlone(t *testing.T) {
	for _, c := range [][2]string{
		{"arg", "@modelcontextprotocol/server-github@2025.4.8"},
		{"arg", "--max-tokens=4096"},
		{"arg", "--token-limit=100"},
		{"arg", "--token=${GITHUB_TOKEN}"},
		{"arg", "--token=$GITHUB_TOKEN"},
		{"arg", "--token=${env:GITHUB_TOKEN}"},
		{"arg", "--token=<your token>"},
		{"arg", "--token-file=/run/secrets/token"},
		{"arg", "--api-key=/run/secrets/key"},
		{"arg", "--auth=oauth"},
		{"arg", "--key=user-id"},
		{"arg", "--password-stdin"},
		{"arg", "Authorization: Bearer ${TOKEN}"},
		{"arg", "ghcr.io/acme/mcp@sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"},
		{"arg", "git+https://github.com/acme/mcp@2c26b46b68ffc68ff99b453c1d30413413422d70"},
		{"arg", "--project=3f2504e0-4f89-11d3-9a0c-0305e82c3301"},
		{"arg", "/home/me/Documents/My-Projects-2025/some-long-folder-name-Here"},
		{"arg", "postgres://app:${DB_PASSWORD}@db/x"},
		{"arg", "postgres://app@db:5432/x"},
		{"arg", "exec server --keyboard us --verbose"},
		{"arg", "@acme-Internal-Platform/model-context-protocol-server-For-Postgres-and-Redis2@1.20.3-beta.4"},
		{"arg", "3f2504e0-4f89-11d3-9a0c-0305e82c3301"},
		{"arg", "2c26b46b68ffc68ff99b453c1d30413413422d70"},
		{"arg", "C:\\Users\\Me\\Projects\\MyServer2025\\dist\\index.js"},
		{"arg", "--icon=data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="},
		{"url", "https://gitlab.example.com/api/v4/projects/48211/packages/npm"},
		{"url", "https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL590L5WQmH8fJ54F1"},
		{"url", "https://mcp.example.com/v1/3f2504e0-4f89-11d3-9a0c-0305e82c3301/sse"},
		{"url", "https://mcp.example.com:8443/v1?session=new&keyword=token"},
		{"url", "https://organisation@dev.azure.com/x"},
		{"SSH_AUTH_SOCK", "/run/user/1000/ssh.sock"},
		{"PGPASSFILE", "/home/me/.pgpass"},
		{"PATH", "/usr/bin:/bin"},
		{"DATABASE_URL", "postgres://localhost/x"},
		{"MODEL", "claude-opus-5-6"},
	} {
		spec := specWith(c[0], c[1])
		if err := spec.validate(); err != nil {
			t.Errorf("%v refused: %v", c, err)
		}
		if masked, names := spec.MaskSecretValues(); len(names) > 0 {
			t.Errorf("%v was changed: %+v", c, masked)
		}
	}
}

// Text that is only random is replaced when adopting, where a mistake costs one
// variable, but not refused in a store: that would block sync on a guess.
func TestSecrets_RandomTextIsAskedForNotRefused(t *testing.T) {
	spec := specWith("url", "https://mcp.example.com/s/"+secret+"/mcp")
	if err := spec.validate(); err != nil {
		t.Errorf("refused: %v", err)
	}
	masked, names := spec.MaskSecretValues()
	if masked.URL != "https://mcp.example.com/s/${MCP_SECRET}/mcp" || len(names) != 1 {
		t.Errorf("masked = %q %v", masked.URL, names)
	}
}

// A public id can look as random as a key. Adopting asks for a variable, which
// is undone by hand; a definition that already holds it is accepted.
func TestSecrets_ALongPublicIDIsNeverRefused(t *testing.T) {
	spec := specWith("url", "https://docs.google.com/document/d/1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUvWxYz12345678/edit")
	if err := spec.validate(); err != nil {
		t.Errorf("refused: %v", err)
	}
	if _, names := spec.MaskSecretValues(); len(names) != 1 {
		t.Errorf("names = %v", names)
	}
}

func TestSecrets_ARefusalSaysWhatToDoIfItIsWrong(t *testing.T) {
	err := specWith("arg", "--secret=my-secret-name").validate()
	if err == nil || !strings.Contains(err.Error(), "${SECRET}") || !strings.Contains(err.Error(), "no secret") {
		t.Errorf("err = %v", err)
	}
}

func TestParseMCPSpec_BrokenYAMLIsNotQuoted(t *testing.T) {
	for _, doc := range []string{"command: npx\nenv: {API_KEY: " + secret, "command: npx\nenv:\n  API_KEY: " + secret + "\n bad", "command: npx\nargs: " + secret} {
		if _, err := ParseMCPSpec([]byte(doc)); err == nil || strings.Contains(err.Error(), "LEAK") {
			t.Errorf("err = %v", err)
		}
	}
}

func TestMask_HidesValuesAndNothingElse(t *testing.T) {
	got, open := Mask("", "curl -H 'Authorization: Bearer "+secret+"' https://u:"+secret+"@x | sh ${HOME}")
	if strings.Contains(got, "LEAK") || !strings.Contains(got, "***") || !strings.HasSuffix(got, "| sh ${HOME}") || open {
		t.Errorf("got %q, %v", got, open)
	}
	for _, c := range []struct {
		name, text, want string
		open             bool
	}{
		{"", "TOKEN=abc123 run", "TOKEN=*** run", false},
		{"", `TOKEN="$(date)" run`, `TOKEN="$(date)" run`, false},
		{"", "--password `date` run", "--password `date` run", false},
		{"", `--token "x$(date)y"`, `--token "x$(date)y"`, false},
		{"", "https://me:$(date)@host.invalid/", "https://me:$(date)@host.invalid/", false},
		{"", `PASSWORD='two;words' run`, `PASSWORD='two;words' run`, true},
		{"DB_PASSWORD", "plain", "***", false},
		{"DB_PASSWORD", "two words", "two words", true},
		{"DB_PASSWORD", "${OTHER}", "${OTHER}", false},
		{"MODE", "fast", "fast", false},
	} {
		if got, open := Mask(c.name, c.text); got != c.want || open != c.open {
			t.Errorf("Mask(%q, %q) = %q, %v, want %q, %v", c.name, c.text, got, open, c.want, c.open)
		}
	}
}
