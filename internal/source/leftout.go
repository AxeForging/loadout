package source

import "github.com/AxeForging/loadout/internal/domain"

const (
	// LeftOutBroken is the reason of a skill that can't be used.
	LeftOutBroken = "unreadable"
	// ItemBroken is the state of your skill when the source's version of it
	// can't be used.
	ItemBroken = "unreadable"
)

// LeftOut is one skill a source holds that can't be used: it leaves out only
// itself. Its name comes from the source and is only ever printed.
type LeftOut struct {
	Kind    domain.ArtifactKind `json:"kind"`
	Name    string              `json:"name"`
	Reason  string              `json:"reason"`
	Problem string              `json:"problem"`
}

func leftOut(sk SkillDir, problem error) LeftOut {
	return LeftOut{Kind: domain.KindSkill, Name: sk.Name, Reason: LeftOutBroken, Problem: problem.Error()}
}

// ItemStatus is a skill of yours whose version in the source can't be used:
// your copy stays as it is.
type ItemStatus struct {
	Kind    domain.ArtifactKind `json:"kind"`
	Name    string              `json:"name"` // in the source
	ID      string              `json:"id"`   // in the store
	State   string              `json:"state"`
	Problem string              `json:"problem"`
}

// Refused is what a plan names but doesn't take, for a JSON answer: the lists
// are never null.
type Refused struct {
	LeftOut []LeftOut    `json:"leftOut"`
	Items   []ItemStatus `json:"items"`
}

func (p *UpdatePlan) Refused() Refused {
	return Refused{append([]LeftOut{}, p.LeftOut...), append([]ItemStatus{}, p.Items...)}
}
