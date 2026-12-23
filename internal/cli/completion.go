package cli

import (
	"context"

	"github.com/urfave/cli/v3"
)

func completionCmd() *cli.Command {
	return &cli.Command{
		Name:  "completion",
		Usage: "Generate shell completion scripts",
		Commands: []*cli.Command{
			{
				Name:  "bash",
				Usage: "Generate bash completion script",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					say("%s", multiline(bashCompletion))
					return nil
				},
			},
			{
				Name:  "zsh",
				Usage: "Generate zsh completion script",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					say("%s", multiline(zshCompletion))
					return nil
				},
			},
			{
				Name:  "fish",
				Usage: "Generate fish completion script",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					say("%s", multiline(fishCompletion))
					return nil
				},
			},
		},
	}
}

const bashCompletion = `# loadout bash completion
_loadout() {
    local cur="${COMP_WORDS[COMP_CWORD]}"
    local commands="init status diff sync install restore adopt new add rm source check update share bundle spec wizard profile loadouts tui serve panel agents lint doctor version completion"
    COMPREPLY=($(compgen -W "${commands}" -- "${cur}"))
}
complete -F _loadout loadout
`

const zshCompletion = `#compdef loadout
_loadout() {
    local -a commands
    commands=(
        'init:Create the canonical store'
        'status:Show the drift matrix per agent'
        'diff:Show what sync would change'
        'sync:Install or update artifacts in agent homes'
        'install:First-time full install into one agent'
        'restore:List or restore pre-write snapshots'
        'adopt:Copy local edits of an installed artifact back into the store'
        'new:Scaffold a new artifact in the store'
        'add:Adopt an existing native artifact into the store'
        'rm:Remove artifacts from the store and all agent homes'
        'source:Follow git repositories'
        'check:Check sources for updates (non-intrusive)'
        'update:Fetch and apply source updates (gated)'
        'share:Put items of your store into a git repo others can follow'
        'bundle:Export/import the store as a shareable artifact'
        'spec:Spec-driven development checklists (files or GitHub issues)'
        'wizard:Guided builder for skills and conventions'
        'profile:Save and reuse named wizard answer sets'
        'loadouts:Named, switchable sets of active artifacts'
        'tui:Interactive dashboard'
        'serve:Local web UI'
        'panel:Print the state for a panel in Grove (--json)'
        'agents:List supported agents'
        'lint:Check skills and commands before they reach an agent'
        'doctor:Verify store, agent homes, blocks and state'
        'version:Print version information'
        'completion:Generate shell completion scripts'
    )
    _describe 'loadout commands' commands
}
_loadout
`

const fishCompletion = `# loadout fish completion
complete -c loadout -f
complete -c loadout -n '__fish_use_subcommand' -a init        -d 'Create the canonical store'
complete -c loadout -n '__fish_use_subcommand' -a status      -d 'Show the drift matrix per agent'
complete -c loadout -n '__fish_use_subcommand' -a diff        -d 'Show what sync would change'
complete -c loadout -n '__fish_use_subcommand' -a sync        -d 'Install or update artifacts in agent homes'
complete -c loadout -n '__fish_use_subcommand' -a install     -d 'First-time full install into one agent'
complete -c loadout -n '__fish_use_subcommand' -a restore     -d 'List or restore pre-write snapshots'
complete -c loadout -n '__fish_use_subcommand' -a adopt       -d 'Copy local edits of an installed artifact back into the store'
complete -c loadout -n '__fish_use_subcommand' -a new         -d 'Scaffold a new artifact in the store'
complete -c loadout -n '__fish_use_subcommand' -a add         -d 'Adopt an existing native artifact into the store'
complete -c loadout -n '__fish_use_subcommand' -a rm          -d 'Remove artifacts from the store and all agent homes'
complete -c loadout -n '__fish_use_subcommand' -a source      -d 'Follow git repositories'
complete -c loadout -n '__fish_use_subcommand' -a check       -d 'Check sources for updates (non-intrusive)'
complete -c loadout -n '__fish_use_subcommand' -a update      -d 'Fetch and apply source updates (gated)'
complete -c loadout -n '__fish_use_subcommand' -a share       -d 'Put items of your store into a git repo others can follow'
complete -c loadout -n '__fish_use_subcommand' -a bundle      -d 'Export/import the store as a shareable artifact'
complete -c loadout -n '__fish_use_subcommand' -a spec        -d 'Spec-driven development checklists (files or GitHub issues)'
complete -c loadout -n '__fish_use_subcommand' -a wizard      -d 'Guided builder for skills and conventions'
complete -c loadout -n '__fish_use_subcommand' -a profile     -d 'Save and reuse named wizard answer sets'
complete -c loadout -n '__fish_use_subcommand' -a loadouts    -d 'Named, switchable sets of active artifacts'
complete -c loadout -n '__fish_use_subcommand' -a tui         -d 'Interactive dashboard'
complete -c loadout -n '__fish_use_subcommand' -a serve       -d 'Local web UI'
complete -c loadout -n '__fish_use_subcommand' -a panel       -d 'Print the state for a panel in Grove (--json)'
complete -c loadout -n '__fish_use_subcommand' -a agents      -d 'List supported agents'
complete -c loadout -n '__fish_use_subcommand' -a lint        -d 'Check skills and commands before they reach an agent'
complete -c loadout -n '__fish_use_subcommand' -a doctor      -d 'Verify store, agent homes, blocks and state'
complete -c loadout -n '__fish_use_subcommand' -a version     -d 'Print version information'
complete -c loadout -n '__fish_use_subcommand' -a completion  -d 'Generate shell completion scripts'
complete -c loadout -n '__fish_seen_subcommand_from sync install switch' -l yes -d 'Apply without asking; what runs something still needs --allow'
complete -c loadout -n '__fish_seen_subcommand_from sync install switch' -l allow -r -d 'Say yes to an item that runs something'
complete -c loadout -n '__fish_seen_subcommand_from sync' -l use -r -d 'Pick whose value a setting gets: <setting>=<item>'
complete -c loadout -n '__fish_seen_subcommand_from update' -l yes -d 'Apply without the confirmation prompt (never discards local edits)'
complete -c loadout -n '__fish_seen_subcommand_from update' -l force-discard -d 'Also apply conflicting items, discarding local edits'
complete -c loadout -n '__fish_seen_subcommand_from update pin' -l dry-run -d 'Print the plan and write nothing'
complete -c loadout -n '__fish_seen_subcommand_from update pin check status list versions' -l json -d 'Print a stable JSON document'
complete -c loadout -n '__fish_seen_subcommand_from pin' -l previous -d 'Go back to the pin before the last update or pin'
complete -c loadout -n '__fish_seen_subcommand_from diff' -l upstream -d 'Diff a sourced skill against its upstream'
complete -c loadout -n '__fish_seen_subcommand_from adopt import' -l settings -x -d 'Only these settings, by name'
complete -c loadout -n '__fish_seen_subcommand_from adopt import' -l as -x -d 'Name of the item in your store'
complete -c loadout -n '__fish_seen_subcommand_from lint' -l json -d 'Print a stable JSON document'
complete -c loadout -n '__fish_seen_subcommand_from lint' -l strict -d 'Exit 1 on warnings too'
complete -c loadout -n '__fish_seen_subcommand_from lint' -l fix -d 'Apply mechanical fixes after showing the diff and asking'
complete -c loadout -n '__fish_seen_subcommand_from share' -l all -d 'Share every item that is not from someone else'
complete -c loadout -n '__fish_seen_subcommand_from share' -l remove -d 'Take this item out of the repo'
complete -c loadout -n '__fish_seen_subcommand_from share' -l not-secret -d 'What looks like a secret in this item is none'
complete -c loadout -n '__fish_seen_subcommand_from share' -l force -d 'Put yours in place of what somebody else changed'
complete -c loadout -n '__fish_seen_subcommand_from share' -l message -d 'The commit message'
complete -c loadout -n '__fish_seen_subcommand_from share' -l yes -d 'Commit without asking, on this machine only'
complete -c loadout -n '__fish_seen_subcommand_from share' -l push -d 'Send the commit without asking'
complete -c loadout -n '__fish_seen_subcommand_from share' -l dry-run -d 'Show it and stop'
complete -c loadout -n '__fish_seen_subcommand_from share' -l json -d 'Print a stable JSON document'
complete -c loadout -n '__fish_seen_subcommand_from lint' -l yes -d 'With --fix: write without the prompt'
complete -c loadout -n '__fish_seen_subcommand_from lint' -l path -r -F -d 'Lint a skills folder that is not a store'
complete -c loadout -n '__fish_seen_subcommand_from lint' -l include-upstream -d 'Count findings on source-owned skills'
complete -c loadout -n '__fish_seen_subcommand_from source' -a 'add check list remove import undo keep-back versions pin unpin' -d 'Source subcommands'
`
