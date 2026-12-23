package domain

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Secrets in an MCP definition. The store is shared, so no field may hold one:
// not only env and headers with a telling name, but also arguments, the
// command and the URL. validate refuses what is clearly a secret;
// MaskSecretValues, used when adopting, also replaces what only looks random.

// secretSpot is one place that held a secret. It never carries the value.
type secretSpot struct {
	place string // `env "PGPASS"`, `argument 3`, `url`
	name  string // the ${NAME} that takes its place
}

type secretScan struct {
	// guess also replaces long random-looking text without any other sign.
	guess bool
	// certain is for text that is shown before a question: what could be more
	// than a value stays. left are those of them that no variable fills.
	certain bool
	left    []string
	spots   []secretSpot
	names   map[string]string // placeholder name -> the value it stands for
}

// scanSecrets returns a copy of the spec with every secret replaced by a
// placeholder, and where they were.
func (m MCPSpec) scanSecrets(guess bool) (MCPSpec, []secretSpot) {
	s := &secretScan{guess: guess, names: map[string]string{}}
	m.Env = s.pairs("env", m.Env)
	m.Headers = s.pairs("header", m.Headers)
	m.Command = s.text("command", "MCP", m.Command)
	m.URL = s.text("url", "MCP", m.URL)
	if len(m.Args) > 0 {
		args := make([]string, len(m.Args))
		for i, a := range m.Args {
			place := fmt.Sprintf("argument %d", i+1)
			if i > 0 && isFlag(m.Args[i-1]) && !isFlag(a) && secretUnder(m.Args[i-1], a) {
				args[i] = s.replace(place+" (after "+m.Args[i-1]+")", m.Args[i-1], a)
				continue
			}
			args[i] = s.text(place, "MCP", a)
		}
		m.Args = args
	}
	return m, s.spots
}

func (s *secretScan) pairs(kind string, in map[string]string) map[string]string {
	if len(in) == 0 {
		return in
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]string, len(in))
	for _, k := range keys {
		place := fmt.Sprintf("%s %q", kind, k)
		if checkSecretValue(k, in[k]) || secretUnder(k, in[k]) {
			out[k] = s.replace(place, k, in[k])
		} else {
			out[k] = s.text(place, k, in[k])
		}
	}
	return out
}

// replace notes a secret and returns its placeholder. Two different secrets
// never share a name.
func (s *secretScan) replace(place, from, value string) string {
	base := placeholderVarName(strings.TrimLeft(from, "-"))
	name := base
	for n := 2; ; n++ {
		if had, taken := s.names[name]; !taken || had == value {
			break
		}
		name = fmt.Sprintf("%s_%d", base, n)
	}
	s.names[name] = value
	s.spots = append(s.spots, secretSpot{place: place, name: name})
	return "${" + name + "}"
}

// plainRe is a value and nothing else: no shell would do anything with it.
var plainRe = regexp.MustCompile(`^(?i:(?:bearer|basic|token) +)?[\w.~+/=:@%,-]*$`)

// swap replaces a secret, except where that could hide something that runs.
func (s *secretScan) swap(place, from, value string) (string, bool) {
	if s.certain && !plainRe.MatchString(value) {
		if !strings.ContainsAny(value, "$`") {
			s.left = append(s.left, value)
		}
		return value, false
	}
	return s.replace(place, from, value), true
}

var (
	pemRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY.*`)
	// pemOnlyRe is a whole private key: full lines of 60 characters or more, a
	// shorter last one, and the end. Words don't look like that.
	pemOnlyRe = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:\s|\\n)*(?:[A-Za-z0-9+/=]{60,}(?:\s|\\n)+)+(?:[A-Za-z0-9+/=]+(?:\s|\\n)+)?-----END [A-Z ]*PRIVATE KEY-----`)
	// tokenRe: formats that announce themselves.
	tokenRe = regexp.MustCompile(`\b(?:gh[pousr]_\w{6,}|github_pat_\w{6,}|glpat-[\w-]{8,}|sk-[\w-]{8,}|[sr]k_(?:live|test)_\w{6,}|whsec_\w{8,}|xox[abeprs]-[\w-]{8,}|xapp-[\w-]{8,}|(?:AKIA|ASIA)[A-Z0-9]{16}|AIza[\w-]{20,}|ya29\.[\w-]{10,}|npm_\w{20,}|pypi-[\w-]{20,}|hf_\w{16,}|dop_v1_\w{16,}|shpat_\w{16,}|figd_[\w-]{16,}|lin_api_\w{16,}|ntn_\w{16,}|tvly-[\w-]{12,}|SG\.[\w-]{16,}\.[\w-]{16,}|ATATT[\w-]{16,}|eyJ[\w-]{8,}\.eyJ[\w-]{8,}\.[\w-]*)`)
	// urlUserRe: scheme://user:password@ and http(s)://token@
	urlUserRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)([^/\s:@"']*)(:[^/\s@"']*)?@`)
	// wholePairRe: an argument that is one KEY=value or Header: value.
	wholePairRe = regexp.MustCompile(`(?s)^(-{0,2}[A-Za-z][\w.-]*)(=|:\s+)(.+)$`)
	// namedRe: a name and what separates it from its value inside longer text
	// (a query, JSON, a shell line with --token value).
	namedRe = regexp.MustCompile(`([A-Za-z][\w.-]*)["']?\s*[=:]\s*["']?|(--?[A-Za-z][\w-]*)\s+["']?`)
	// bareRe is an unquoted value; a ${VAR} or <template> in it stays whole.
	bareRe = regexp.MustCompile(`^(?i:(?:bearer|basic|token)\s+)?(?:\$\{[^}]*\}|<[^<>]*>|[^\s"'&;,}#])+`)
	// randomRe: candidates for a value that is random and nothing else. An
	// inline image is taken as a whole, so that it can be left alone.
	randomRe = regexp.MustCompile(`data:image/[\w.+-]+;base64,[A-Za-z0-9+/=]*|[A-Za-z0-9_-]{32,}`)
)

// text replaces the secrets inside a value whose name says nothing.
func (s *secretScan) text(place, from, v string) string {
	if v == "" {
		return v
	}
	if m := wholePairRe.FindStringSubmatch(v); m != nil && secretUnder(m[1], m[3]) {
		if r, ok := s.swap(place+" ("+m[1]+")", m[1], m[3]); ok {
			return m[1] + m[2] + r
		}
	}
	pem := pemRe
	if s.certain {
		pem = pemOnlyRe
	}
	v = pem.ReplaceAllStringFunc(v, func(t string) string { return s.replace(place, from+"_KEY", t) })
	v = s.userOf(place, from, v)
	v = s.named(place, v)
	v = tokenRe.ReplaceAllStringFunc(v, func(t string) string { return s.replace(place, from+"_TOKEN", t) })
	if s.guess {
		v = randomRe.ReplaceAllStringFunc(v, func(t string) string {
			if strings.HasPrefix(t, "data:") || !looksRandom(t) {
				return t
			}
			return s.replace(place, from+"_SECRET", t)
		})
	}
	return v
}

// userOf replaces the password, or the token in its place, of the addresses in v.
func (s *secretScan) userOf(place, from, v string) string {
	return submatch(urlUserRe, v, func(m []string) string {
		scheme, user, pass := m[1], m[2], strings.TrimPrefix(m[3], ":")
		switch {
		case pass != "" && !harmless(pass):
			pass, _ = s.swap(place, from+"_PASSWORD", pass)
			return scheme + user + ":" + pass + "@"
		case pass == "" && strings.HasPrefix(strings.ToLower(scheme), "http") && len(user) >= 16 && strings.ContainsAny(user, "0123456789"):
			user, _ = s.swap(place, from+"_TOKEN", user)
			return scheme + user + m[3] + "@"
		}
		return m[0]
	})
}

// named replaces the secret values that follow a telling name inside text.
func (s *secretScan) named(place, v string) string {
	var out strings.Builder
	for {
		m := namedRe.FindStringSubmatchIndex(v)
		if m == nil {
			out.WriteString(v)
			return out.String()
		}
		name := ""
		for g := 2; g < len(m); g += 2 {
			if m[g] >= 0 {
				name = v[m[g]:m[g+1]]
			}
		}
		out.WriteString(v[:m[1]])
		quote := v[m[1]-1]
		v = v[m[1]:]
		value := bareRe.FindString(v)
		if quote == '"' || quote == '\'' {
			value, _, _ = strings.Cut(v, string(quote))
		}
		if !isFlag(value) && secretUnder(name, value) {
			if r, ok := s.swap(place+" ("+name+")", name, value); ok {
				out.WriteString(r)
				v = v[len(value):]
			}
		}
	}
}

func submatch(re *regexp.Regexp, v string, f func([]string) string) string {
	return re.ReplaceAllStringFunc(v, func(t string) string { return f(re.FindStringSubmatch(t)) })
}

func isFlag(a string) bool { return strings.HasPrefix(a, "-") && len(a) > 1 }

// strongNames end the name of a value that is a secret whatever it looks like;
// weakNames also name harmless things (--auth oauth, --key id), so there the
// value has to look like one.
var (
	strongNames = map[string]bool{"token": true, "secret": true, "password": true, "passwd": true, "passphrase": true, "pass": true, "pgpass": true, "pwd": true, "apikey": true, "authorization": true, "bearer": true, "credential": true, "credentials": true}
	weakNames   = map[string]bool{"key": true, "auth": true, "pat": true, "cookie": true, "session": true, "sig": true, "signature": true}
	keyKinds    = map[string]bool{"api": true, "access": true, "secret": true, "private": true, "auth": true, "license": true, "signing": true, "encryption": true, "subscription": true}
)

// secretUnder reports whether value is a secret given the name of its flag,
// variable, header or query field.
func secretUnder(name, value string) bool {
	words := nameWords(name)
	if len(words) == 0 || harmless(value) {
		return false
	}
	last := words[len(words)-1]
	strong := strongNames[last] || (last == "key" && len(words) > 1 && keyKinds[words[len(words)-2]])
	for _, end := range []string{"token", "password", "passwd", "secret", "apikey"} {
		strong = strong || strings.HasSuffix(last, end)
	}
	if strong {
		// A path names the file the secret is in, unless it is a password.
		return !looksLikePath(value) || strings.Contains(last, "pass")
	}
	return weakNames[last] && len(value) >= 16 && strings.ContainsAny(value, "0123456789") && !looksLikePath(value)
}

// nameWords splits --api-key, API_KEY and apiKey into lower-case words.
func nameWords(name string) []string {
	var b strings.Builder
	prev := rune(0)
	for _, r := range name {
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			b.WriteByte(' ')
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteByte(' ')
		}
		prev = r
	}
	return strings.Fields(b.String())
}

var (
	// referenceRe: the value comes from elsewhere (${VAR}, $VAR, ${env:VAR}).
	referenceRe = regexp.MustCompile(`\$\{[A-Za-z_][\w.]*(?::[A-Za-z_]\w*)?\}|\$[A-Za-z_]\w*`)
	templateRe  = regexp.MustCompile(`^<[^<>]*>$`)
)

// harmless: a reference with at most a word like "Bearer" before it, a
// <template>, or a plain switch.
func harmless(v string) bool {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", "true", "false", "none", "null":
		return true
	}
	if templateRe.MatchString(v) {
		return true
	}
	return referenceRe.MatchString(v) && onlyWords(referenceRe.ReplaceAllString(v, ""))
}

func onlyWords(s string) bool {
	for _, r := range s {
		if !isPlainWordRune(r) {
			return false
		}
	}
	return true
}

func looksLikePath(v string) bool {
	for _, p := range []string{"/", "./", "../", "~/", "file:"} {
		if strings.HasPrefix(v, p) {
			return true
		}
	}
	return len(v) > 2 && v[1] == ':' && v[2] == '\\'
}

// looksRandom: upper case, lower case and digits, spread like noise. Hashes,
// commit ids and UUIDs have one case only and pass: they are common in
// arguments and no secret.
func looksRandom(s string) bool {
	var upper, lower, digit bool
	count := map[rune]float64{}
	for _, r := range s {
		upper = upper || unicode.IsUpper(r)
		lower = lower || unicode.IsLower(r)
		digit = digit || unicode.IsDigit(r)
		count[r]++
	}
	if !upper || !lower || !digit {
		return false
	}
	bits := 0.0
	for _, n := range count {
		p := n / float64(len(s))
		bits -= p * math.Log2(p)
	}
	return bits >= 4
}

// Mask hides the secrets in text that is shown before a question; name is what
// the text is the value of, if anything. It only hides what is a value and
// nothing else: text a shell would act on stays, and open reports that a
// secret may be readable in it.
func Mask(name, text string) (masked string, open bool) {
	s := &secretScan{guess: true, certain: true, names: map[string]string{}}
	if checkSecretValue(name, text) || secretUnder(name, text) {
		if _, ok := s.swap("", "X", text); ok {
			return "***", false
		}
	}
	masked = s.text("", "X", text)
	for _, spot := range s.spots {
		masked = strings.ReplaceAll(masked, "${"+spot.name+"}", "***")
	}
	return masked, slices.ContainsFunc(s.left, func(v string) bool { return strings.Contains(masked, v) })
}

// LooksSecret reports whether a line of a file could hold a secret. It is for
// what leaves the machine, so it also says yes where Mask can't be sure.
func LooksSecret(line string) bool {
	masked, open := Mask("", line)
	return open || masked != line || pemRe.MatchString(line)
}

var (
	// tokenNameRe is the name right before a value: NAME=, "name": or
	// --name, with at most a word like Bearer between. One inside a path or an
	// address (/tmp/token=x) is no name.
	tokenNameRe = regexp.MustCompile(`(?:^|[\s"'{(,;&?])(?:(-{0,2}[A-Za-z][\w.-]*)["']?(?:=|:[ \t]*)["']?(?i:(?:bearer|basic|token)[ \t]+)?|(--?[A-Za-z][\w-]*)[ \t]+["']?|(?i:(bearer))[ \t]+["']?)$`)
	// afterTokenRe: the word ends here. Before a "/" or a "." it is part of a path.
	afterTokenRe = regexp.MustCompile("^(?:$|[\\s\"'`;|&<>(){}\\[\\]$,#])")
)

// MaskTokens hides tokens in text that gets run; before is what stands in
// front of it, like a flag. Anything could be named like a token, so one is
// hidden only where a name says that a secret stands there, and never where a
// program, a file or an address could. It is one unbroken word, so nothing
// that a shell acts on can hide behind the stars.
func MaskTokens(before, text string) (masked string, hidden bool) {
	all := before + text
	var out strings.Builder
	from := len(before)
	for _, at := range tokenRe.FindAllStringIndex(all, -1) {
		if at[0] < from || !isToken(all[at[0]:at[1]]) || !afterTokenRe.MatchString(all[at[1]:]) || !secretPlace(all, at[0]) {
			continue
		}
		out.WriteString(all[from:at[0]] + "***")
		from, hidden = at[1], true
	}
	return out.String() + all[from:], hidden
}

// secretPlace reports whether the value that starts at in text has the name of
// a secret in front of it. A variable that is used again could be a program.
func secretPlace(text string, at int) bool {
	line := text[strings.LastIndex(text[:at], "\n")+1 : at]
	m := tokenNameRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	name := m[1] + m[2] + m[3]
	return SecretName(name) && !strings.Contains(text, "$"+name) && !strings.Contains(text, "${"+name)
}

// isToken tells a token from a word that starts like one: it is long and has a
// digit in it.
func isToken(s string) bool {
	return len(s) >= 20 && strings.ContainsAny(s, "0123456789")
}

// MaskWord hides a value that is one word, and looks like a secret by itself.
func MaskWord(s string) (masked string, hidden bool) {
	if isToken(s) && tokenRe.FindString(s) == s || randomRe.FindString(s) == s && looksRandom(s) {
		return "***", true
	}
	return s, false
}

// MaskAddress hides the password and the secret fields of an address. The host
// and the path stay.
func MaskAddress(s string) (masked string, hidden bool) {
	scan := &secretScan{certain: true, names: map[string]string{}}
	address, _, _ := strings.Cut(s, "?")
	query := s[len(address):]
	masked = scan.userOf("", "X", address) + scan.named("", query)
	for _, spot := range scan.spots {
		masked = strings.ReplaceAll(masked, "${"+spot.name+"}", "***")
	}
	return masked, masked != s
}

// HasPrivateKey reports whether a file holds a whole private key, not only a
// mention or a shortened example of one.
func HasPrivateKey(raw []byte) bool { return pemOnlyRe.Match(raw) }

// SecretName reports whether a value under this name must not be shown.
func SecretName(name string) bool {
	return secretKeyRe.MatchString(name) || secretUnder(name, "x")
}
