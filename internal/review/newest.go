package review

import (
	"path"
	"regexp"
	"strings"
)

const newest = "downloads the newest version each time"

var (
	// packageRunners download a package and start it, by command or by command
	// and first word.
	packageRunners = regexp.MustCompile(`^(npx|bunx|pnpx|uvx|(npm|pnpm|yarn|bun) (exec|x|dlx)|pipx run|uv tool run)$`)
	// fixedRe is a package that always means the same version, or a local path.
	fixedRe = regexp.MustCompile(`(@|==)v?\d+\.\d+\.\d+[\w.+-]*$|@[0-9a-f]{40}$|^(\.{0,2}/|file:)`)
	// namesRe are flags that name a package.
	namesRe = regexp.MustCompile(`^(-p|--package|--from|--with|--spec)$`)
)

// fetchesNewest reports whether the words start a package that isn't fixed to
// a version. When in doubt it is: then the line says too much, not too little.
func fetchesNewest(words []string) bool {
	program := func(i int) string {
		if i >= len(words) {
			return ""
		}
		name := path.Base(strings.ReplaceAll(strings.Trim(words[i], `"'`), `\`, "/"))
		return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(name), ".cmd"), ".exe")
	}
	for i := range words {
		one := program(i)
		two := one + " " + program(i+1)
		switch {
		case packageRunners.MatchString(one):
			return !fixed(words[i+1:])
		case packageRunners.MatchString(two):
			return !fixed(words[i+2:])
		case packageRunners.MatchString(two + " " + program(i+2)):
			return !fixed(words[i+3:])
		}
	}
	return false
}

// fixed looks at a runner's words: the packages named by flags, or else the
// first word that is no flag.
func fixed(words []string) bool {
	var named []string
	for i, w := range words {
		w = strings.Trim(w, `"'`)
		flag, value, joined := strings.Cut(w, "=")
		switch {
		case joined && namesRe.MatchString(flag):
			named = append(named, value)
		case namesRe.MatchString(w) && i+1 < len(words):
			named = append(named, strings.Trim(words[i+1], `"'`))
		}
	}
	if len(named) == 0 {
		for _, w := range words {
			if w = strings.Trim(w, `"'`); !strings.HasPrefix(w, "-") {
				named = append(named, w)
				break
			}
		}
	}
	for _, p := range named {
		if !fixedRe.MatchString(p) {
			return false
		}
	}
	return len(named) > 0
}
