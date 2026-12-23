package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/config"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

// newsAge is after how long a count says nothing any more.
const newsAge = 7 * 24 * time.Hour

// checkOnRunTimeout is how long a check that nobody asked for just now may
// hold up the prompt.
const checkOnRunTimeout = 5 * time.Second

// printNews ends 'status' and 'sync' with one line about the sources, from
// what the last check found. It is for a person at a terminal: a pipe gets the
// same output as ever. It asks the network only for someone who set
// updates.checkOnRun: at most once a day, for a few seconds, and quietly.
func printNews(ctx context.Context, cmd *cli.Command) {
	if !atTerminal() {
		return
	}
	m, err := newSourceManager(cmd)
	if err != nil {
		return
	}
	now := time.Now()
	news := m.News(now)
	if cfg, err := config.Load(); err == nil && cfg.Updates.CheckOnRun && news.Sources > 0 &&
		now.Sub(news.TriedAt) >= max(24, time.Duration(cfg.Updates.IntervalHours))*time.Hour {
		ctx, cancel := context.WithTimeout(ctx, checkOnRunTimeout)
		_, _ = m.CheckItems(ctx) // what failed is remembered, too
		cancel()
		now = time.Now()
		news = m.News(now)
	}
	if line := newsLine(news, now); line != "" {
		say("\n%s\n", line)
	}
}

// newsLine is empty when there is nothing to say.
func newsLine(n source.News, now time.Time) string {
	if n.CheckedAt.IsZero() {
		return ""
	}
	age := now.Sub(n.CheckedAt)
	if age >= newsAge {
		return fmt.Sprintf("Your sources were last checked %d days ago: loadout check", int(age.Hours()/24))
	}
	var parts []string
	next := "loadout check"
	if n.Updates > 0 {
		parts, next = append(parts, counted(n.Updates, "update")), "loadout update"
	}
	if n.New > 0 {
		parts = append(parts, counted(n.New, "new item"))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("%s from your sources (checked %s): %s", strings.Join(parts, " and "), ago(age), next)
}

func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
