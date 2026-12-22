package landed

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/zima-oss/jackstay/internal/cards"
	settings "github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/project"
	"github.com/zima-oss/jackstay/internal/release"
	"github.com/zima-oss/jackstay/internal/remote"
)

// Policy is a project's card policy: how its cards are named and where they are, and the switches
// of a branch's binding to them, read from the committed jackstay.json on cards.branch. Every
// command that reads the policy reads this one copy, whatever a checkout or a work branch says.
type Policy struct {
	// Ref is the ref cards.branch was read as (ResolveBranch), and Commit the commit it was at:
	// everything of the policy, and the card files read with it, is that one commit's.
	Ref, Commit string
	Rules       cards.Rules
	// Exclusive is cards.exclusive (off when not set) and BindingDefaults cards.binding_defaults
	// (on when not set).
	Exclusive, BindingDefaults bool
	// Unbindable are the branches no binding is for, by the key that names each: cards.branch and
	// release.base.
	Unbindable map[string]string
	// section is the whole `cards` section of that commit's file, for Landings.
	section Section
}

// NoSectionError is a project that keeps no cards: the jackstay.json on cards.branch has no `cards`
// section, or the checkout's has none and there is no branch main to look at instead. It unwraps to
// its *project.Problem (exit 2).
type NoSectionError struct{ problem error }

func (none *NoSectionError) Error() string { return none.problem.Error() }

// Unwrap is the problem as a command reports it.
func (none *NoSectionError) Unwrap() error { return none.problem }

// ReadPolicy reads the card policy of the repository git asks. Which branch is cards.branch and
// which remote is github.remote come from checkout, the jackstay.json of the caller's checkout; the
// rest from the committed file on that branch. Nothing is fetched. A *project.Problem (exit 2) when
// there is no such branch, or its file has no usable `cards` section; GitFailed tells git failing
// apart. checkout is loaded as for ResolveBranch.
func ReadPolicy(git gitcli.Git, checkout settings.Config) (Policy, error) {
	return ReadPolicyWithin(context.Background(), git, checkout)
}

// ReadPolicyWithin is ReadPolicy, ended when ctx ends.
func ReadPolicyWithin(ctx context.Context, git gitcli.Git, checkout settings.Config) (Policy, error) {
	here := repoWith(git, checkout)
	here.within = ctx
	return here.readPolicy(checkout)
}

// ReadPolicyFetched is ReadPolicy for a caller that has just fetched branch from remote: when branch
// is cards.branch, that remote's copy is the one asked first, so that another remote's older copy is
// not read in its place. The local branch is still read where it is ahead.
func ReadPolicyFetched(git gitcli.Git, checkout settings.Config, remote, branch string) (Policy, error) {
	here := repoWith(git, checkout)
	if cardsBranch(checkout.Section("cards")) == branch {
		here.remote = remote
	}
	return here.readPolicy(checkout)
}

// readPolicy is ReadPolicy, the branch looked for on here's remote first.
func (here repo) readPolicy(checkout settings.Config) (Policy, error) {
	branch := cardsBranch(checkout.Section("cards"))
	ref, err := here.resolveBranch(branch)
	var absent *noBranchError
	if errors.As(err, &absent) && checkout.Section("cards") == nil {
		return Policy{}, &NoSectionError{project.Fail("jackstay.json has no `cards` section, and %v", err)}
	}
	if err != nil {
		return Policy{}, err
	}
	commit, err := here.run(nil, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return Policy{}, err
	}
	commit = strings.TrimSpace(commit)
	loaded, err := here.configAt(commit)
	if err != nil {
		return Policy{}, &project.Problem{Code: 2, Message: fmt.Sprintf("jackstay.json on %s (%s) cannot be used: %v", ref, short(commit), err), Cause: err}
	}
	members := loaded.Section("cards")
	if members == nil {
		return Policy{}, &NoSectionError{project.Fail("jackstay.json on %s (%s) has no `cards` section: this project has not taken up the `Card:` line",
			ref, short(commit))}
	}
	section, err := sectionFrom(members)
	if err != nil {
		return Policy{}, project.Fail("jackstay.json on %s (%s): %v", ref, short(commit), err)
	}
	policy := Policy{Ref: ref, Commit: commit, Rules: section.Rules, BindingDefaults: true, section: section,
		Unbindable: map[string]string{release.BaseOf(loaded): "release.base"}}
	policy.Unbindable[branch] = "cards.branch"
	if value, set := members["exclusive"].(bool); set {
		policy.Exclusive = value
	}
	if value, set := members["binding_defaults"].(bool); set {
		policy.BindingDefaults = value
	}
	return policy, nil
}

// Landings are what landed for each card, as `jst cards` reads it, all from policy's commit: its
// history joined with the snapshots in its tree, a revert cancelling a closing landing.
func (policy Policy) Landings(ctx context.Context, git gitcli.Git) ([]Entry, error) {
	here := repo{git: git, within: ctx}
	paths, err := here.treePaths(policy.Commit)
	if err != nil {
		return nil, err
	}
	entries, _, err := here.landings(policy.section, policy.Commit, paths, func(name string) (string, error) {
		return here.run(nil, "show", policy.Commit+":"+name)
	})
	return entries, err
}

// CardFile is where a card's file was found: the commit, and its path there.
type CardFile struct {
	Commit, Path string
}

// CardFiles are the files of the cards ids, by ID: a card's file at work (the branch's tip, or the
// commit it starts from; "" for none) first, else the one on cards.branch. A card with neither is
// left out.
func (policy Policy) CardFiles(git gitcli.Git, work string, ids []string) (map[string]CardFile, error) {
	here := repo{git: git}
	found := map[string]CardFile{}
	for _, commit := range []string{work, policy.Commit} {
		if commit == "" {
			continue
		}
		paths, err := here.treePaths(commit)
		if err != nil {
			return nil, err
		}
		files := policy.Rules.Files(paths)
		for _, id := range ids {
			if _, known := found[id]; !known && len(files[id]) > 0 {
				found[id] = CardFile{Commit: commit, Path: files[id][0]}
			}
		}
	}
	return found, nil
}

// ResolveBranch is the ref cards.branch is read from in the repository git asks, for every command
// that reads cards: the remote-tracking copy (that of github.remote first, when checkout, the
// caller's jackstay.json, sets it), unless the local branch is ahead of it. checkout must be loaded
// with `github` and `cards` needed (config.Load): it leaves out an unusable section nobody needs, and
// another remote's copy would be read without a word.
func ResolveBranch(git gitcli.Git, checkout settings.Config) (string, error) {
	return repoWith(git, checkout).resolveBranch(cardsBranch(checkout.Section("cards")))
}

// repoWith is the repository git asks, with the remote checkout's `github.remote` names.
func repoWith(git gitcli.Git, checkout settings.Config) repo {
	return repo{git: git, remote: remote.ConfiguredRemote(checkout.Section("github"))}
}

// cardsBranch is cards.branch of a `cards` section, "main" when it is not set.
func cardsBranch(section map[string]any) string {
	if name, _ := section["branch"].(string); name != "" {
		return name
	}
	return "main"
}

// configAt is the jackstay.json at the top of commit, its `extends` read at the same commit (empty
// without the file); an error when the file itself or its `cards` section is unusable.
func (here repo) configAt(commit string) (settings.Config, error) {
	read := func(relative string) ([]byte, bool, error) {
		listed, err := here.run(nil, "ls-tree", "-z", "--full-tree", commit, "--", relative)
		if err != nil || listed == "" {
			return nil, false, err
		}
		data, err := here.run(nil, "show", commit+":"+relative)
		return []byte(data), err == nil, err
	}
	data, exists, err := read(settings.Name)
	if err != nil || !exists {
		return nil, err
	}
	loaded, _, err := settings.ResolveData(data, read)
	if err != nil {
		return nil, err
	}
	problems := settings.SectionProblems(loaded)
	for _, section := range []string{"", "cards"} {
		if found := problems.Of(section); len(found) > 0 {
			return nil, &settings.Error{Message: strings.Join(found, "; ")}
		}
	}
	return loaded, nil
}
