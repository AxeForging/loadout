package engine

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

// RemovalWarning documents an artifact × agent × relPath the engine could
// not safely remove automatically, and why. Never silent — always surfaced
// to the caller.
type RemovalWarning struct {
	Artifact string
	Agent    domain.AgentID
	RelPath  string
	Reason   string
	// Path is the full one of a file that can't be read now. What loadout put
	// there is still noted, for a later run.
	Path string
}

// StateKey identifies one artifact × agent state.yaml record.
type StateKey struct {
	Artifact string
	Agent    domain.AgentID
}

// RemovalOptions tunes PlanRemoval.
type RemovalOptions struct {
	// Force also removes targets whose on-disk content no longer matches what
	// loadout installed (drifted) — mirrors sync's --force conflict semantics.
	// Without it, drifted targets are left in place with a warning.
	Force bool
	// RemoveStore adds the artifact's store files (manifest + content) to the
	// plan's StoreFiles so the pre-write snapshot captures them; the actual
	// store deletion stays with store.RemoveArtifact — the engine never writes
	// into the store.
	RemoveStore bool
	// Unrecorded also looks for what is in an agent without an install record.
	Unrecorded bool
	// Agents limits the uninstall to these agents (empty = all).
	Agents []domain.AgentID
}

// StoreFile is a store-side path a removal will delete or rewrite (the
// manifest). Captured in the pre-write snapshot so `loadout restore` can
// resurrect a removed artifact even in a store that isn't git-tracked.
type StoreFile struct {
	RelPath string
	AbsPath string
	IsDir   bool
	Op      Op
}

// RemovalPlan is what removing a set of previously-installed artifacts
// would do. Performs no writes.
type RemovalPlan struct {
	// Items are Apply-able changes: OpDelete for MergeReplace targets (a
	// skill's whole directory collapses into one item per artifact×agent),
	// OpUpdate for MergeBlock block-strip rewrites.
	Items []Item
	// ClearState lists artifact×agent pairs whose state.yaml record should
	// be dropped once ApplySwitch runs — including pairs with zero Items
	// (MergeJSON targets left in place; blocks already absent).
	ClearState []StateKey
	// StoreFiles lists store-side files the caller intends to delete after
	// ApplyRemoval (populated by RemovalOptions.RemoveStore). They are
	// snapshotted before any write but never written by the engine.
	StoreFiles []StoreFile
	// RetainState maps artifact×agent groups to the install records that must
	// SURVIVE the state clear: targets skipped because they drifted. Keeping
	// them is what lets a later `rm --force` still recognize the file as
	// loadout-installed instead of having forgotten it.
	RetainState map[StateKey]map[string]string
	Warnings    []RemovalWarning
	Skips       []Skip
	// Held is filled by ApplySwitch/ApplyRemoval: targets left alone, with
	// their install records, because they changed after the plan was made.
	Held []Held
	// Waiting is filled by ApplySwitch: what stays installed because it
	// protects something and its removal got no yes of its own.
	Waiting []Ask
	allowed map[string]bool
}

// PlanRemoval computes what removing a set of previously-installed artifact
// IDs would do. Unlike Plan, it is sourced from state.yaml (not the live
// manifest) for the set of relative paths, so it still works correctly for
// artifact IDs that have since been removed from the store manifest — it
// just can't determine a merge strategy for those, and falls back to a
// Warning (leave the file, clear the state record) rather than guessing.
// Performs no writes.
func (e *Engine) PlanRemoval(ctx context.Context, artifactIDs []string, opts RemovalOptions) (*RemovalPlan, error) {
	st, err := e.loadState()
	if err != nil {
		return nil, fmt.Errorf("load state: %w", err)
	}

	rp := &RemovalPlan{RetainState: map[StateKey]map[string]string{}}
	skippedAgents := map[domain.AgentID]bool{}
	dirQueued := map[string]bool{}
	startedIn := map[StateKey]string{}
	storeTouched := false
	if opts.RemoveStore {
		// Before anything is uninstalled: may these store files be deleted?
		for _, id := range artifactIDs {
			if art, found := e.Store.Artifact(id); found {
				if err := e.Store.CheckReplaceable(art); err != nil {
					return nil, fmt.Errorf("%w — delete those files yourself, or use --keep-store to only uninstall", err)
				}
			}
		}
	}

	done := map[string]bool{}
	for _, artID := range artifactIDs {
		agents := st.Artifacts[artID]
		agentIDs := make([]string, 0, len(agents))
		for a := range agents {
			if (Filter{Agents: opts.Agents}).wantsAgent(domain.AgentID(a)) {
				agentIDs = append(agentIDs, a)
			}
		}
		if _, found := e.Store.Artifact(artID); found && opts.Unrecorded {
			for _, ad := range e.Registry.All() {
				if !slices.Contains(agentIDs, string(ad.ID())) {
					agentIDs = append(agentIDs, string(ad.ID()))
				}
			}
		}
		sort.Strings(agentIDs)

		for _, agentStr := range agentIDs {
			agentID := domain.AgentID(agentStr)
			relPaths, recorded := agents[agentStr]
			skey := StateKey{Artifact: artID, Agent: agentID}
			if recorded {
				rp.ClearState = append(rp.ClearState, skey)
			}
			// retain keeps a drift-skipped target's install record alive so a
			// later `rm --force` still recognizes it as loadout-installed.
			retain := func(rels ...string) {
				if rp.RetainState[skey] == nil {
					rp.RetainState[skey] = map[string]string{}
				}
				for _, r := range rels {
					rp.RetainState[skey][r] = relPaths[r]
				}
			}

			ad, ok := e.Registry.Get(agentID)
			if !ok {
				if !skippedAgents[agentID] {
					rp.Skips = append(rp.Skips, Skip{Agent: agentID, Reason: "agent not registered"})
					skippedAgents[agentID] = true
				}
				continue
			}
			det, err := ad.Detect(ctx)
			if err != nil || !det.Installed {
				if recorded && !skippedAgents[agentID] {
					reason := det.WhyNotInstalled()
					if err != nil {
						reason = fmt.Sprintf("detect failed: %v", err)
					}
					rp.Skips = append(rp.Skips, Skip{Agent: agentID, Reason: reason})
					skippedAgents[agentID] = true
				}
				continue
			}

			art, found := e.Store.Artifact(artID)
			rendered := map[string]adapter.TargetFile{}
			if found {
				if content, err := e.Store.Content(art); err == nil {
					if targets, err := ad.Render(art, content); err == nil {
						for _, tf := range targets {
							// State records are keyed the same way Plan keys
							// them, so non-default roots resolve here too.
							rendered[e.stateKey(tf.Root, tf.RelPath)] = tf
						}
					}
					if opts.Unrecorded {
						more, file := e.findUnrecorded(rp, ad, det.Home, art, content, relPaths, opts.Force)
						if maps.Copy(more, relPaths); len(more) > 0 {
							relPaths = more
						}
						if file != "" {
							startedIn[skey] = file
						}
					}
				}
			}

			relPathList := make([]string, 0, len(relPaths))
			for rel := range relPaths {
				relPathList = append(relPathList, rel)
			}
			sort.Strings(relPathList)

			for _, relPath := range relPathList {
				tf, ok := rendered[relPath]
				if !ok && found {
					tf, ok = e.recordedTarget(art, relPath, relPaths[relPath])
				}
				if !ok {
					rp.Warnings = append(rp.Warnings, RemovalWarning{
						Artifact: artID, Agent: agentID, RelPath: relPath,
						Reason: "cannot determine how this file was merged (artifact no longer resolves the same way) — left on disk untouched, state record cleared",
					})
					continue
				}
				abs := ""
				base, err := e.resolveBase(tf.Root, det.Home)
				if err != nil {
					err = fmt.Errorf("cannot resolve target root: %w", err)
				} else {
					abs, err = joinUnder(base, tf.RelPath)
				}
				if err != nil {
					rp.Warnings = append(rp.Warnings, RemovalWarning{
						Artifact: artID, Agent: agentID, RelPath: relPath,
						Reason: fmt.Sprintf("%v — left on disk untouched, state record cleared", err),
					})
					continue
				}

				// unreadable leaves what can't be read alone, and noted.
				unreadable := func(at string, err error) {
					rp.Warnings = append(rp.Warnings, RemovalWarning{
						Artifact: artID, Agent: agentID, RelPath: relPath, Path: at,
						Reason: fmt.Sprintf("this can't be read, so nothing is taken out of it: %v", err),
					})
					retain(relPath)
				}

				// readCurrent reads a shared file; when it is gone there is
				// nothing of ours left in it.
				readCurrent := func(abs string) ([]byte, bool) {
					current, err := readFile(abs, projectOf(tf.Root, abs, tf.RelPath))
					if err != nil && !os.IsNotExist(err) {
						unreadable(abs, err)
					}
					return current, err == nil
				}

				switch tf.Merge {
				case adapter.MergeReplace:
					owned, err := ad.Owned(det.Home)
					if err != nil {
						rp.Warnings = append(rp.Warnings, RemovalWarning{Artifact: artID, Agent: agentID, RelPath: relPath, Reason: fmt.Sprintf("could not determine ownership: %v", err)})
						continue
					}
					if !ownsPath(owned, relPath) {
						rp.Warnings = append(rp.Warnings, RemovalWarning{Artifact: artID, Agent: agentID, RelPath: relPath, Reason: "target path is outside this adapter's declared ownership — refusing to delete"})
						continue
					}
					if art.Kind == domain.KindSkill {
						skillsDir := filepath.Join(det.Home, "skills")
						dirAbs := filepath.Join(skillsDir, art.ID)
						if err := store.CheckInside(skillsDir, dirAbs); err != nil {
							rp.Warnings = append(rp.Warnings, RemovalWarning{Artifact: artID, Agent: agentID, RelPath: relPath, Reason: err.Error()})
							continue
						}
						key := string(agentID) + "|" + dirAbs
						if dirQueued[key] {
							continue
						}
						dirQueued[key] = true
						if !opts.Force {
							if drifted, why := skillDirDrifted(dirAbs, det.Home, relPaths); drifted {
								rp.Warnings = append(rp.Warnings, RemovalWarning{
									Artifact: artID, Agent: agentID, RelPath: filepath.ToSlash(filepath.Join("skills", art.ID)),
									Reason: fmt.Sprintf("%s — left on disk (re-run with --force to remove; a snapshot is taken first)", why),
								})
								prefix := filepath.ToSlash(filepath.Join("skills", art.ID)) + "/"
								for rel := range relPaths {
									if strings.HasPrefix(rel, prefix) {
										retain(rel)
									}
								}
								continue
							}
						}
						seen, err := readTarget(dirAbs, true, "")
						if err != nil {
							unreadable(dirAbs, err)
							continue
						}
						records := map[string]string{}
						for rel, hash := range relPaths {
							if strings.HasPrefix(rel, "skills/"+art.ID+"/") {
								records[rel] = hash
							}
						}
						rp.Items = append(rp.Items, Item{
							Agent: agentID, Artifact: art, RelPath: filepath.ToSlash(filepath.Join("skills", art.ID)),
							AbsPath: dirAbs, Op: OpDelete, IsDir: true, DeleteRoot: skillsDir, Merge: adapter.MergeReplace,
							seen: seen, removes: true, records: records,
						})
						continue
					}
					seen, err := readTarget(abs, false, projectOf(tf.Root, abs, tf.RelPath))
					if err != nil {
						unreadable(abs, err)
						continue
					}
					if !opts.Force {
						if seen.exists && store.HashBytes(seen.data) != relPaths[relPath] {
							rp.Warnings = append(rp.Warnings, RemovalWarning{
								Artifact: artID, Agent: agentID, RelPath: relPath,
								Reason: "content changed since loadout installed it — left on disk (re-run with --force to remove; a snapshot is taken first)",
							})
							retain(relPath)
							continue
						}
					}
					rp.Items = append(rp.Items, Item{
						Agent: agentID, Artifact: art, RelPath: relPath, AbsPath: abs,
						Op: OpDelete, IsDir: false, Merge: adapter.MergeReplace,
						seen: seen, removes: true, records: map[string]string{relPath: relPaths[relPath]},
					})

				case adapter.MergeBlock:
					current, ok := readCurrent(abs)
					if !ok {
						continue
					}
					newContent, blockFound, err := adapter.RemoveBlock(current, art.ID)
					if err != nil {
						rp.Warnings = append(rp.Warnings, RemovalWarning{
							Artifact: artID, Agent: agentID, RelPath: relPath,
							Reason: "block is structurally broken (no end marker) — run 'loadout doctor' to fix, then retry",
						})
						continue
					}
					if !blockFound {
						continue // already absent
					}
					if !opts.Force {
						block := adapter.ExtractBlock(current, art.ID)
						if block != nil && store.HashBytes(bytes.TrimRight(block, "\n")) != relPaths[relPath] {
							rp.Warnings = append(rp.Warnings, RemovalWarning{
								Artifact: artID, Agent: agentID, RelPath: relPath,
								Reason: "managed block content changed since loadout installed it — left in place (re-run with --force to remove; a snapshot is taken first)",
							})
							retain(relPath)
							continue
						}
					}
					mode := tf.Mode
					if info, statErr := os.Stat(abs); statErr == nil {
						mode = info.Mode()
					}
					rp.Items = append(rp.Items, Item{
						Agent: agentID, Artifact: art, RelPath: relPath, AbsPath: abs,
						Mode: mode, Merge: adapter.MergeBlock, Current: current, Exists: true,
						Desired: newContent, Op: OpUpdate,
						seen: onDisk{current, true}, removes: true, records: map[string]string{relPath: relPaths[relPath]},
					})

				case adapter.MergeJSON:
					current, ok := readCurrent(abs)
					if !ok {
						continue
					}
					keys, _ := recordedKeys(relPaths[relPath], tf.Content)
					if keys == nil {
						// An old record of another fragment: what still has
						// the store's value goes, anything else is an edit.
						keys, _ = recordedKeys(store.HashBytes(tf.Content), tf.Content)
					}
					// What an artifact that stays also set is still its own.
					keys = withoutShared(keys, e.otherKeys(st, ad, relPath, func(id string) bool {
						return id == artID || slices.Contains(artifactIDs, id) && !done[id]
					}))
					back := st.befores[st.group(agentID)][relPath]
					newContent, changed, drifted, err := jsonRemove(current, keys, removalMode(art.Kind, opts.Force), back)
					if err != nil {
						unreadable(abs, err)
						continue
					}
					if art.Kind == domain.KindHook {
						if newContent, err = (Item{Agent: agentID, Artifact: art, Merge: tf.Merge}).withNeeds(newContent); err != nil {
							unreadable(abs, err)
							continue
						}
						for _, id := range startsScriptOf(agentID, art.ID, newContent) {
							startedIn[StateKey{Artifact: artID, Agent: id}] = abs
						}
					}
					for _, p := range drifted {
						reason := fmt.Sprintf("value at %q differs from what loadout installed — left in place (re-run with --force to remove; a snapshot is taken first)", p)
						if art.Kind == domain.KindSettings && !opts.Force {
							reason = fmt.Sprintf("you changed %s after loadout set it, so yours stays", p)
						}
						if opts.Force {
							reason = fmt.Sprintf("installed entry at %q was edited or already removed by hand — cannot be identified anymore, left in place", p)
						}
						rp.Warnings = append(rp.Warnings, RemovalWarning{Artifact: artID, Agent: agentID, RelPath: relPath, Reason: reason})
					}
					if !changed {
						if len(drifted) > 0 && !opts.Force && art.Kind != domain.KindSettings {
							retain(relPath)
						}
						continue // nothing of ours present (or drift kept it whole)
					}
					mode := tf.Mode
					if info, statErr := os.Stat(abs); statErr == nil {
						mode = info.Mode()
					}
					rp.Items = append(rp.Items, Item{
						Agent: agentID, Artifact: art, RelPath: tf.RelPath, AbsPath: abs,
						Mode: mode, Merge: adapter.MergeJSON, Current: current, Exists: true,
						Desired: newContent, Op: OpUpdate, Root: tf.Root, StateKey: relPath,
						gone: keys, back: back, force: opts.Force, Notes: back.lostSecrets(keys),
						seen: onDisk{current, true}, removes: true, records: map[string]string{relPath: relPaths[relPath]},
					})
				}
			}
		}

		done[artID] = true

		// What is still in a file that can't be read needs the store's copy.
		stays := slices.ContainsFunc(rp.Warnings, func(w RemovalWarning) bool { return w.Path != "" && w.Artifact == artID })
		if opts.RemoveStore && !stays {
			if art, found := e.Store.Artifact(artID); found {
				storeTouched = true
				abs := filepath.Join(e.Store.Root, art.Path)
				_, shared := e.Store.UsedByOther(art.Path, artifactIDs...)
				if info, err := os.Stat(abs); err == nil && !shared {
					rp.StoreFiles = append(rp.StoreFiles, StoreFile{
						RelPath: filepath.ToSlash(art.Path), AbsPath: abs,
						IsDir: info.IsDir(), Op: OpDelete,
					})
				}
			}
		}
	}

	e.startedElsewhere(rp, startedIn)
	rp.keepStartedScripts(startedIn)

	// All of an artifact or nothing: an entry in a file that can't be read
	// still starts the hook's script.
	rp.Items = slices.DeleteFunc(rp.Items, func(it Item) bool {
		stays := slices.ContainsFunc(rp.Warnings, func(w RemovalWarning) bool {
			return w.Path != "" && w.Artifact == it.Artifact.ID && w.Agent == it.Agent
		})
		if stays {
			rp.retain(it)
		}
		return stays
	})

	// Removing any manifest entry rewrites loadout.yaml — capture it too so a
	// restore brings the entry back, not just the content files.
	if storeTouched {
		rp.StoreFiles = append(rp.StoreFiles, StoreFile{
			RelPath: store.ManifestFile,
			AbsPath: filepath.Join(e.Store.Root, store.ManifestFile),
			Op:      OpUpdate,
		})
	}

	return rp, nil
}

// skillDirDrifted reports whether a skill's installed directory differs from
// what loadout recorded at install time: any edited file, or any file loadout
// did not put there. A missing directory is not drift — there is nothing left
// to protect.
func skillDirDrifted(dirAbs, home string, recorded map[string]string) (bool, string) {
	var reason string
	err := filepath.WalkDir(dirAbs, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(home, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		want, ok := recorded[rel]
		if !ok {
			reason = fmt.Sprintf("%s was not installed by loadout", rel)
			return fs.SkipAll
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if store.HashBytes(raw) != want {
			reason = fmt.Sprintf("%s changed since loadout installed it", rel)
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return false, ""
		}
		return true, fmt.Sprintf("could not verify directory contents: %v", err)
	}
	return reason != "", reason
}

func removalMode(kind domain.ArtifactKind, force bool) removeMode {
	switch {
	case force:
		return removeForced
	case kind == domain.KindSettings:
		return removeValues // each setting stands for itself
	}
	return removeUnits
}

func ownsPath(owned []string, relPath string) bool {
	relPath = filepath.ToSlash(relPath)
	for _, prefix := range owned {
		if strings.HasPrefix(relPath, prefix) {
			return true
		}
	}
	return false
}

// ApplySwitch performs an install Plan and a RemovalPlan as one write pass,
// gated by a single confirm call covering both. Like every write pass it can
// end anywhere and the state file still knows what is there (see
// unfinished.go), so the same switch can be run again, or everything removed.
func (e *Engine) ApplySwitch(ctx context.Context, install *Plan, removal *RemovalPlan, confirm func(*Plan, *RemovalPlan) bool) (installed, removed int, err error) {
	instChanges := install.Changes()
	remChanges := removal.Items
	if len(instChanges) == 0 && len(remChanges) == 0 {
		return 0, 0, nil
	}
	if confirm == nil || !confirm(install, removal) {
		return 0, 0, ErrNotConfirmed
	}

	err = e.alone(func() error {
		instChanges = install.holdBack()
		removal.leaveOut(install)
		remChanges = removal.holdBack()
		var inPlace []Item // installs with nothing to write, as things stand
		for _, it := range install.Items {
			if it.Op == OpNoop && heldReason(it) == "" {
				inPlace = append(inPlace, it)
			}
		}

		// Removals first: an artifact on its way out can share a key or a list
		// entry with one that stays, and what stays has the last word. For the
		// same reason an install that was already in place is merged again when a
		// removal rewrote its file.
		rewritten := map[string]bool{}
		for _, it := range remChanges {
			rewritten[it.AbsPath] = rewritten[it.AbsPath] || it.Merge != adapter.MergeReplace
		}
		if err := e.rememberReplaced(install); err != nil {
			return err
		}
		again := slices.DeleteFunc(inPlace, func(it Item) bool { return !rewritten[it.AbsPath] })
		targets := append(itemSnapTargets(instChanges), itemSnapTargets(remChanges)...)
		return e.carryOut("switch", slices.Concat(install.Items, remChanges), targets, func() error {
			if err := each(remChanges, removeItem); err != nil {
				return err
			}
			return each(slices.Concat(instChanges, again), writeChange)
		}, func(st *state) {
			install.record(st)
			clearState(*st, removal)
		})
	})
	if err != nil {
		return 0, 0, err
	}
	return len(instChanges), len(remChanges), nil
}

// holdBack returns the plan's items that may be removed and moves the ones
// that changed since the plan was made to Held, keeping their install records.
func (rp *RemovalPlan) holdBack() []Item {
	ready, held := splitHeld(entriesFirst(rp.Items))
	rp.Held = held
	for _, h := range held {
		rp.retain(h.Item)
		for i := range rp.Items {
			if rp.Items[i].sameTarget(h.Item) {
				rp.Items[i].held = true
			}
		}
	}
	return ready
}

// retain keeps the install records of an item that stays.
func (rp *RemovalPlan) retain(it Item) {
	key := StateKey{Artifact: it.Artifact.ID, Agent: it.Agent}
	if rp.RetainState[key] == nil {
		rp.RetainState[key] = map[string]string{}
	}
	maps.Copy(rp.RetainState[key], it.records)
}

// leaveOut takes what still needs a yes out of the plan, all of the artifact:
// a guard's script is no use without the entry that starts it.
func (rp *RemovalPlan) leaveOut(install *Plan) {
	rp.Waiting = rp.Asks(install)
	rp.Items = slices.DeleteFunc(rp.Items, func(it Item) bool {
		waits := slices.ContainsFunc(rp.Waiting, func(a Ask) bool {
			return a.Artifact.ID == it.Artifact.ID && slices.Contains(a.Agents, it.Agent)
		})
		if waits {
			rp.retain(it)
		}
		return waits
	})
}

// removeItem executes one removal item: OpDelete unlinks (idempotently — an
// already-absent path is a safe no-op), anything else takes the artifact's
// part out of the file as it is on disk right now: other artifacts removed in
// the same run, and other programs, have written to it since the plan.
func removeItem(it Item) error {
	if it.Op == OpDelete {
		if it.IsDir {
			if it.DeleteRoot == "" {
				return fmt.Errorf("refusing to delete folder %s: no folder it must stay inside", it.AbsPath)
			}
			return store.RemoveInside(it.DeleteRoot, it.AbsPath)
		}
		if err := os.Remove(it.AbsPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	current, err := readFile(it.AbsPath, it.project())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", it.AbsPath, err)
	}
	var changed bool
	it.Desired, changed, err = it.takeOut(current)
	if err != nil {
		return fmt.Errorf("%s (%s): %w", it.RelPath, it.Artifact.ID, err)
	}
	if !changed {
		return nil
	}
	return writeItem(it)
}

// takeOut returns a file without the artifact's part.
func (it Item) takeOut(current []byte) (left []byte, changed bool, err error) {
	if it.Merge == adapter.MergeBlock {
		return adapter.RemoveBlock(current, it.Artifact.ID)
	}
	left, changed, _, err = jsonRemove(current, it.gone, removalMode(it.Artifact.Kind, it.force), it.back)
	if err == nil {
		left, err = it.withNeeds(left)
	}
	return left, changed, err
}

// ApplyRemoval performs a RemovalPlan as one confirmed write pass: snapshot
// (trigger "rm", including the store files the caller is about to delete),
// remove/rewrite every item, clear the state records, save state once. It
// honors the same confirmation invariant as Apply: nil or false confirm
// writes nothing. Store deletion itself stays with store.RemoveArtifact,
// called by the CLI afterwards — a crash in between leaves the artifact in
// the store, and re-running rm converges.
func (e *Engine) ApplyRemoval(ctx context.Context, rp *RemovalPlan, confirm func(*RemovalPlan) bool) (int, error) {
	if len(rp.Items) == 0 && len(rp.ClearState) == 0 && len(rp.StoreFiles) == 0 {
		return 0, nil
	}
	if confirm == nil || !confirm(rp) {
		return 0, ErrNotConfirmed
	}
	var items []Item
	err := e.alone(func() error {
		items = rp.holdBack()

		// Store files ride under the same 'store' pseudo-agent that source
		// updates and bundle imports use (spec 008), so restore round-trips
		// through one consistent snapshot layout.
		targets := itemSnapTargets(items)
		for _, sf := range rp.StoreFiles {
			targets = append(targets, snapTarget{
				agent: SnapshotAgent, relPath: sf.RelPath, absPath: sf.AbsPath,
				op: sf.Op, mode: 0o644, isDir: sf.IsDir, root: adapter.RootAgentHome,
			})
		}
		remove := func() error { return each(items, removeItem) }
		return e.carryOut("rm", items, targets, remove, func(st *state) { clearState(*st, rp) })
	})
	if err != nil {
		return 0, err
	}
	return len(items), nil
}

// clearState drops the plan's artifact×agent install records, except for
// drift-skipped targets, whose records shrink to the retained subset instead
// of vanishing — forgetting them would make a later --force removal treat the
// file as never-installed.
func clearState(st state, rp *RemovalPlan) {
	for _, k := range rp.ClearState {
		if kept := rp.RetainState[k]; len(kept) > 0 {
			st.setGroup(k.Artifact, string(k.Agent), kept)
			continue
		}
		st.removeGroup(k.Artifact, string(k.Agent))
	}
}

// writeChange writes one install item. Shared-file strategies (managed
// blocks, JSON) re-merge the item's fragment into the file as it is on disk
// right now, not the plan-time Desired: when an earlier item in the same
// run was held back (spec 010), or forced through, the plan-time chain does
// not match what is actually on disk, and re-merging keeps every other
// block/key exactly as it is. For MergeReplace this is identical to Desired.
func writeChange(it Item) error {
	if it.Merge == adapter.MergeReplace {
		return writeItem(it)
	}
	current, err := readFile(it.AbsPath, it.project())
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", it.AbsPath, err)
	}
	desired, err := it.merge(current)
	if err != nil {
		return fmt.Errorf("%s (%s): %w", it.RelPath, it.Artifact.ID, err)
	}
	if exists && bytes.Equal(current, desired) {
		return nil
	}
	it.Desired = desired
	return writeItem(it)
}

// writeItem writes one item's full content. The permissions of a file that
// exists are the person's choice and stay: ~/.claude.json is 0600 because it
// holds credentials. A script only gains the execute bits it needs, for those
// who can read it. A new file gets the adapter's mode, and a new settings or
// MCP file is private, since tokens end up in those.
func writeItem(it Item) error {
	if err := store.CheckFile(it.project(), it.AbsPath); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(it.AbsPath), 0o755); err != nil {
		return err
	}
	checkpoint()
	mode := it.Mode
	if it.Merge == adapter.MergeJSON {
		mode = 0o600
	}
	info, statErr := os.Stat(it.AbsPath)
	if err := os.WriteFile(it.AbsPath, it.Desired, mode); err != nil {
		return fmt.Errorf("write %s: %w", it.AbsPath, err)
	}
	checkpoint()
	if statErr != nil || it.Merge != adapter.MergeReplace {
		return nil
	}
	old := info.Mode().Perm()
	if want := old | it.Mode&0o111&(old>>2); want != old {
		return os.Chmod(it.AbsPath, want)
	}
	return nil
}
