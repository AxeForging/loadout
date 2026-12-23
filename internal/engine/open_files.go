package engine

import (
	"context"
	"os"
	"slices"

	"github.com/AxeForging/loadout/internal/domain"
)

// OpenConfigFiles names the settings and MCP files of installed agents that
// other users of the machine may read. loadout keeps the mode a file has, so
// one that was made too open stays so.
func (e *Engine) OpenConfigFiles(ctx context.Context) []string {
	var open []string
	for _, ad := range e.Registry.All() {
		det, err := ad.Detect(ctx)
		if err != nil || !det.Installed {
			continue
		}
		settings := domain.Content{Files: map[string][]byte{string(ad.ID()) + ".yaml": []byte("probe: true\n")}}
		for kind, content := range map[domain.ArtifactKind]domain.Content{domain.KindMCP: probeMCP.content, domain.KindSettings: settings} {
			if !ad.Supports(kind) {
				continue
			}
			targets, err := ad.Render(domain.Artifact{ID: "loadout-probe", Kind: kind}, content)
			if err != nil {
				continue
			}
			for _, tf := range targets {
				abs, err := e.targetPath(tf, det.Home)
				if err != nil {
					continue
				}
				if info, err := os.Stat(abs); err == nil && info.Mode().Perm()&0o044 != 0 && !slices.Contains(open, abs) {
					open = append(open, abs)
				}
			}
		}
	}
	slices.Sort(open)
	return open
}
