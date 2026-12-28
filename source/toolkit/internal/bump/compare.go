package bump

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/execcontent"
	"github.com/pedromvgomes/agentic-toolkit/internal/linkfs"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Root is what a comparison resolves: an entry manifest, or a stack file on
// its own. Exactly one of Entry and Stack is set. For a stack, FS holds the
// file at Path; for an entry manifest, FS is rooted at the project root every
// path it names resolves from, and Path is where the manifest sits in it.
type Root struct {
	Entry *stack.EntryManifest
	Stack *stack.Stack
	FS    fs.FS
	Path  string
	// Catalog marks a stack a catalog publishes. A consumer on any platform
	// can extend it, so it resolves for every platform: a requirement only a
	// non-Claude fallback declares is reached, and a Pin reached that way is
	// compared. Otherwise a stack resolves for Claude alone.
	Catalog bool
}

// ResolveStack resolves r's stack through p for the platforms r renders
// for: every platform for a Catalog root, Claude otherwise.
func (r Root) ResolveStack(p resolver.SourceProvider) (*resolver.Plan, error) {
	if r.Catalog {
		return resolver.ResolveStackFor(r.Stack, r.FS, r.Path, p, definitions.AllPlatforms)
	}
	return resolver.ResolveStack(r.Stack, r.FS, r.Path, p)
}

func (r Root) resolve(p resolver.SourceProvider) (*resolver.Plan, error) {
	switch {
	case r.Entry != nil && r.Stack != nil:
		return nil, errors.New("bump: root sets both an entry manifest and a stack")
	case r.Entry != nil:
		return resolver.Resolve(r.Entry, r.FS, p)
	case r.Stack != nil:
		return r.ResolveStack(p)
	}
	return nil, errors.New("bump: root sets neither an entry manifest nor a stack")
}

// Request is one comparison: the root resolved with every lock row frozen,
// against the same root with Move's row at its candidate commit.
type Request struct {
	Root Root
	Lock *lockfile.Lockfile
	// Frozen provides every locked source as the lockfile pins it.
	Frozen resolver.SourceProvider
	// Live resolves the sources no lock row covers, and fetches the
	// candidate commit.
	Live *Live
	Move Move
	// Consumer is the lockfile the repository commits. A reference written
	// without a ref is credited to a Pin this lock holds only when it holds
	// one row for the url, so rows Lock adds for the unlocked sources a scan
	// reaches do not change the count. A Pin it does not hold is counted
	// against Lock. Nil uses Lock.
	Consumer *lockfile.Lockfile
	// Base is the locked side of the comparison. It is the same for every
	// Move of one Root and Lock, so a caller comparing many shares one; nil
	// resolves it for this request alone.
	Base *Base
}

// Base is the root resolved with every lock row frozen, and the content
// hashed from it. It is resolved on first use and hashed per source once,
// however many Moves compare against it. It is not safe for concurrent use.
type Base struct {
	root Root
	prov *Provider
	plan *resolver.Plan
	err  error
	done bool
	hash map[srcKey]map[string]item
	// shared holds hashes across the Bases of several roots; see HashCache.
	shared *HashCache
	// local caches the sources each local stack file names, by path, so a
	// file is parsed once however many Moves ask who references a Pin.
	local map[string][]srcKey
}

// HashCache shares the content hashed from a source between the Bases of
// several roots. A root's hash of a source depends on which of the source's
// Definitions and stack files the root selects and on the commit it reads
// them at, so an entry is keyed by the source, its locked commit and that
// selection: two roots share one only when all three are equal, and a root
// selecting a different set of Definitions from the same commit hashes its
// own. It is not safe for concurrent use.
type HashCache struct {
	m      map[hashKey]map[string]item
	hashed int
}

// hashKey is what a hashed source's content is a function of.
type hashKey struct {
	src srcKey
	sha string
	// selection is the Definitions and stack files the root takes from src.
	selection string
}

// NewHashCache returns an empty HashCache.
func NewHashCache() *HashCache {
	return &HashCache{m: map[hashKey]map[string]item{}}
}

// NewBase returns the locked side for root under lock. frozen and live are
// the providers the Requests that share it carry. cache, when not nil, shares
// hashed content with the Bases of other roots; nil hashes for this Base alone.
func NewBase(root Root, lock *lockfile.Lockfile, frozen resolver.SourceProvider, live *Live, cache *HashCache) *Base {
	return &Base{root: root, prov: NewProvider(frozen, lock, live, nil), hash: map[srcKey]map[string]item{}, shared: cache, local: map[string][]srcKey{}}
}

func (b *Base) resolve() (*resolver.Plan, error) {
	if !b.done {
		b.plan, b.err = b.root.resolve(b.prov)
		b.done = true
	}
	return b.plan, b.err
}

// localRefs returns the sources the local stack file p names. A file that
// does not parse names none.
func (b *Base) localRefs(fsys fs.FS, p string) []srcKey {
	if refs, ok := b.local[p]; ok {
		return refs
	}
	var refs []srcKey
	if st, err := stack.ParseInFS(fsys, p); err == nil {
		refs = stackRefs(st)
	}
	b.local[p] = refs
	return refs
}

// content hashes what the locked side resolves from the source k.
func (b *Base) content(k srcKey) (map[string]item, error) {
	if c, ok := b.hash[k]; ok {
		return c, nil
	}
	var (
		key       hashKey
		shareable bool
	)
	if b.shared != nil {
		key, shareable = b.hashKey(k)
	}
	if shareable {
		if c, ok := b.shared.m[key]; ok {
			b.hash[k] = c
			return c, nil
		}
	}
	c, err := contentOf(b.plan, b.prov, map[srcKey]bool{k: true}, false)
	if err != nil {
		return nil, err
	}
	b.hash[k] = c
	if b.shared != nil {
		b.shared.hashed++
		if shareable {
			b.shared.m[key] = c
		}
	}
	return c, nil
}

// hashKey names the content content(k) hashes. It reports false when the
// commit k was read at is unknown, which leaves the hash unshared.
func (b *Base) hashKey(k srcKey) (hashKey, bool) {
	sha := ""
	if row, ok := b.prov.lockedRows[k]; ok {
		sha = row.SHA
	} else if r, ok := b.prov.reachedLive(k); ok {
		sha = r.SHA
	}
	if sha == "" {
		return hashKey{}, false
	}
	sel, ok := selection(b.plan, b.prov, k)
	if !ok {
		return hashKey{}, false
	}
	return hashKey{src: k, sha: sha, selection: sel}, true
}

// selection lists what contentOf takes from the source k: each Definition
// with its directory in the repository, its entry path and the files its copy actions read, and each stack
// file. Two plans with the same selection from the same commit hash the same.
//
// A Definition's EntryPath is relative to its SourceFS, and a bundle's
// SourceFS is a subtree of the repository: same-named bundles at different
// paths of one commit differ only by that directory, so it is part of the
// selection. It reports false when a Definition's directory in its repository
// cannot be determined, so that selection is never shared.
func selection(plan *resolver.Plan, prov *Provider, k srcKey) (string, bool) {
	var parts []string
	for _, r := range renderedBy(plan) {
		d := r.PlannedDefinition
		if (srcKey{URL: d.SourceURL, Ref: d.SourceRef}) != k {
			continue
		}
		dir, ok := locationIn(d.SourceFS, d.RepoFS)
		if !ok {
			return "", false
		}
		part := []string{"definition", string(d.Category), d.Name, dir, d.EntryPath}
		if r.fallbackFor != "" {
			part = append([]string{"fallback", string(r.fallbackFor)}, part[1:]...)
		}
		for _, a := range d.Actions {
			if a.Copy != nil {
				part = append(part, a.Copy.From)
			}
		}
		parts = append(parts, strings.Join(part, "\x00"))
	}
	for _, id := range plan.StackOrder {
		if sk, p, ok := stackFile(id, prov.requested); ok && sk == k {
			parts = append(parts, "stack\x00"+p)
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, "\x01"), true
}

// locationIn returns the directory of repo that sub is the subtree of, "." when
// sub is repo itself. fs.Sub keeps the directory in an unexported field, which
// is read by reflection. fs.Sub flattens a subtree of a subtree into one, so
// sub is either repo or a single subtree directly over it; anything else
// reports false.
func locationIn(sub, repo fs.FS) (string, bool) {
	if sameFS(sub, repo) {
		return ".", true
	}
	v := reflect.ValueOf(sub)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct || v.Type().Elem().Name() != "subFS" {
		return "", false
	}
	inner, dir := v.Elem().FieldByName("fsys"), v.Elem().FieldByName("dir")
	if !inner.IsValid() || !dir.IsValid() || dir.Kind() != reflect.String || inner.Kind() != reflect.Interface || inner.IsNil() {
		return "", false
	}
	next, ok := reflect.NewAt(inner.Type(), inner.Addr().UnsafePointer()).Elem().Interface().(fs.FS)
	if !ok || !sameFS(next, repo) {
		return "", false
	}
	return path.Clean(dir.String()), true
}

// sameFS reports whether a and b are the same filesystem value. Filesystem
// types such as fstest.MapFS are not comparable, so those are compared by the
// identity of their backing storage.
func sameFS(a, b fs.FS) bool {
	if a == nil || b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	switch va.Kind() {
	case reflect.Map, reflect.Pointer, reflect.Slice, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return va.Pointer() == vb.Pointer()
	}
	if !va.Type().Comparable() {
		return false
	}
	return a == b
}

// ChangeKind is what part of a Pin's content a Change is in.
type ChangeKind string

const (
	// ChangeDefinition is a Definition's own source files: the file, or the
	// whole bundle directory of a skill or agent.
	ChangeDefinition ChangeKind = "definition"
	// ChangeCopy is a file or tree a Definition's `copy` action reads from
	// its repository.
	ChangeCopy ChangeKind = "copy"
	// ChangeStackFile is a stack file read from the Pin's source or from a
	// source the candidate newly reaches.
	ChangeStackFile ChangeKind = "stack-file"
)

// ChangeOp is how a piece of content differs between the two sides.
type ChangeOp string

const (
	ChangeAdded    ChangeOp = "added"
	ChangeRemoved  ChangeOp = "removed"
	ChangeModified ChangeOp = "modified"
)

// Source is a repository and ref, named without having been contacted.
type Source struct {
	URL string
	Ref string
}

// Change is one piece of content that differs between the locked commit and
// the candidate.
type Change struct {
	Kind ChangeKind
	Op   ChangeOp
	// Category and Name identify the Definition, for definition and copy
	// changes.
	Category definitions.Category
	Name     string
	// Path is the `copy` action's source path, or the stack file's path
	// in its repository.
	Path string
	// Script reports that the non-markdown or executable files of a
	// definition or copy change differ between the sides.
	Script bool
	// SourceURL is the repository a stack file was read from.
	SourceURL string
}

// DefinitionRef names a Definition.
type DefinitionRef struct {
	Category definitions.Category
	Name     string
}

// Executable is a Definition on the candidate side that a platform executes
// on its own.
type Executable struct {
	Category  definitions.Category
	Name      string
	Reason    execcontent.Reason
	SourceURL string
	SourceRef string
}

// Child is a source the candidate side reaches and the locked side does
// not. Its status is its own: a waiting child is reported waiting under its
// parent and never changes what the parent's policy decided.
type Child struct {
	Reached
	// Locked reports a source a lock row already pins; it is resolved
	// frozen and has no status of its own to judge.
	Locked bool
	// Executable lists the child's Definitions that are executable.
	Executable []Executable
}

// Comparison is what moving one lock row changes in the content a root
// resolves to.
type Comparison struct {
	Move Move
	// Reached reports that the locked side's resolution touches the Pin at
	// all. A lock row nothing reaches compares unchanged.
	Reached bool
	// Changed reports that some referenced content differs. Rendered output
	// is never compared, only what it is rendered from.
	Changed bool
	Changes []Change
	// Children are the sources the candidate newly reaches.
	Children []Child
	// Unfetched lists the sources a waiting candidate introduces that were
	// not contacted, so the content behind them is not compared. A comparison
	// that lists one reports Changed: the candidate reaches somewhere the
	// locked commit does not.
	Unfetched []Source
	// Shadowed lists Definitions the Pin's source provides that another
	// entry overrides (resolver.DiagOverride). They contribute no change,
	// whatever their content does.
	Shadowed []DefinitionRef
	// Executable lists the executable Definitions among those that changed
	// or are newly reached on the candidate side.
	Executable []Executable
	// Origins are the identifiers of the stacks that reference the Pin, as
	// resolver.PlannedDefinition.StackName spells them: "" is the root
	// itself and a "local:" prefix is a stack in the consumer's own tree.
	Origins []string
	// UpstreamOnly reports a Pin referenced only from stacks outside the
	// consumer's tree, which the consumer cannot rewrite.
	UpstreamOnly bool
}

// Compare resolves req.Root twice, frozen and with req.Move applied, and
// reports what differs in the content resting on the moved Pin.
//
// The content compared is, per Definition the Pin's source provides, its
// source files or bundle and the files its `copy` actions read from the
// repository, plus every stack file read from the Pin's source; on the
// candidate side the same is added for every source it newly reaches. Every
// lock row other than the moved one stays at its locked commit on both sides.
func Compare(req Request) (*Comparison, error) {
	if req.Live == nil {
		return nil, errors.New("bump: nil Live")
	}
	if req.Frozen == nil {
		return nil, errors.New("bump: nil frozen provider")
	}
	locked := req.Base
	if locked == nil {
		locked = NewBase(req.Root, req.Lock, req.Frozen, req.Live, nil)
	}
	baseProv := locked.prov
	base, err := locked.resolve()
	if err != nil {
		return nil, fmt.Errorf("resolve at the locked commit: %w", err)
	}
	move := req.Move
	candProv := NewProvider(req.Frozen, req.Lock, req.Live, &move)
	cand, err := req.Root.resolve(candProv)
	if err != nil {
		unfetched, rest := splitUnfetched(err)
		if len(rest) > 0 || len(unfetched) == 0 {
			if len(rest) == 0 {
				rest = []error{err}
			}
			return nil, fmt.Errorf("resolve at candidate %s (%s): %w", move.CandidateRef, move.CandidateSHA, errors.Join(rest...))
		}
		out := &Comparison{
			Move:      move,
			Reached:   hasSource(base, srcKey{URL: move.URL, Ref: move.Ref}),
			Changed:   true,
			Unfetched: unfetched,
		}
		out.Origins = origins(req, locked, base, baseProv)
		out.UpstreamOnly = upstreamOnly(out.Reached, out.Origins)
		return out, nil
	}

	baseKey := srcKey{URL: move.URL, Ref: move.Ref}
	candKey := srcKey{URL: move.URL, Ref: move.CandidateRef}
	out := &Comparison{Move: move, Reached: hasSource(base, baseKey)}

	children := newSources(base, cand, candKey)
	candSet := map[srcKey]bool{candKey: true}
	for _, k := range children {
		candSet[k] = true
	}

	before, err := locked.content(baseKey)
	if err != nil {
		return nil, fmt.Errorf("hash the locked commit: %w", err)
	}
	if hasSource(base, candKey) && candKey != baseKey {
		// Another lock row already provides what the candidate ref's own
		// content resolves to; content it provides is not new.
		other, err := locked.content(candKey)
		if err != nil {
			return nil, fmt.Errorf("hash the locked commit: %w", err)
		}
		merged := make(map[string]item)
		maps.Copy(merged, other)
		maps.Copy(merged, before)
		before = merged
	}
	after, err := contentOf(cand, candProv, candSet, true)
	if err != nil {
		return nil, fmt.Errorf("hash the candidate: %w", err)
	}
	out.Changes = diff(before, after)
	out.Changed = len(out.Changes) > 0

	out.Executable = executableChanged(cand, out.Changes)
	for _, k := range children {
		out.Children = append(out.Children, childOf(cand, candProv, k))
	}
	out.Shadowed = shadowed(move.URL, map[*resolver.Plan]string{base: move.Ref, cand: move.CandidateRef})
	out.Origins = origins(req, locked, base, baseProv)
	out.UpstreamOnly = upstreamOnly(out.Reached, out.Origins)
	return out, nil
}

// upstreamOnly reports a reached Pin whose every origin is a stack outside
// the consumer's tree.
func upstreamOnly(reached bool, origins []string) bool {
	if !reached || len(origins) == 0 {
		return false
	}
	for _, o := range origins {
		if isOwnStack(o) {
			return false
		}
	}
	return true
}

// splitUnfetched walks a joined error tree and returns, sorted and without
// duplicates, every source an *UnfetchedError names, and the leaf errors that
// are anything else. A resolution that failed for any other reason is not a
// comparison, whatever else it also left unfetched.
func splitUnfetched(err error) ([]Source, []error) {
	seen := map[Source]bool{}
	var rest []error
	var walk func(error)
	walk = func(e error) {
		switch x := e.(type) {
		case nil:
		case *UnfetchedError:
			seen[Source{URL: x.URL, Ref: x.Ref}] = true
		case interface{ Unwrap() []error }:
			for _, c := range x.Unwrap() {
				walk(c)
			}
		case interface{ Unwrap() error }:
			// An error whose Unwrap is nil, such as a ParseError built without
			// a wrapped cause, is a leaf: dropping it would hide a candidate
			// that cannot be resolved.
			if inner := x.Unwrap(); inner != nil {
				walk(inner)
			} else {
				rest = append(rest, e)
			}
		default:
			rest = append(rest, e)
		}
	}
	walk(err)
	out := make([]Source, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Source) int {
		return cmp.Or(strings.Compare(a.URL, b.URL), strings.Compare(a.Ref, b.Ref))
	})
	return out, rest
}

func hasSource(p *resolver.Plan, k srcKey) bool {
	for _, s := range p.Sources {
		if s.URL == k.URL && s.Ref == k.Ref {
			return true
		}
	}
	return false
}

// newSources lists, sorted, the sources cand reaches that base does not,
// leaving out the moved Pin's own candidate key.
func newSources(base, cand *resolver.Plan, moved srcKey) []srcKey {
	var out []srcKey
	for _, s := range cand.Sources {
		k := srcKey{URL: s.URL, Ref: s.Ref}
		if k == moved || hasSource(base, k) {
			continue
		}
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b srcKey) int {
		return cmp.Or(strings.Compare(a.URL, b.URL), strings.Compare(a.Ref, b.Ref))
	})
	return out
}

func childOf(cand *resolver.Plan, prov *Provider, k srcKey) Child {
	c := Child{}
	if r, ok := prov.reachedLive(k); ok {
		c.Reached = r
	} else {
		c.Reached = Reached{URL: k.URL, Ref: k.Ref, Status: ReachEligible}
		c.Locked = true
		for _, s := range cand.Sources {
			if s.URL == k.URL && s.Ref == k.Ref {
				c.SHA = s.SHA
			}
		}
	}
	for _, r := range renderedBy(cand) {
		d := r.PlannedDefinition
		if d.SourceURL != k.URL || d.SourceRef != k.Ref {
			continue
		}
		if reason, ok := execcontent.Detect(d.Definition); ok {
			c.Executable = appendNewExecutable(c.Executable, executableOf(d, reason))
		}
	}
	return c
}

// appendNewExecutable appends e to out unless out already holds it: a winner
// and a fallback from the same source can name the same Definition.
func appendNewExecutable(out []Executable, e Executable) []Executable {
	if slices.Contains(out, e) {
		return out
	}
	return append(out, e)
}

// renderedDef is a Definition a plan renders on some platform: a winner, or
// a fallback a platforms-narrowed winner displaced, with fallbackFor naming
// the first platform in definitions.AllPlatforms order that renders it.
type renderedDef struct {
	resolver.PlannedDefinition
	fallbackFor definitions.Platform
}

// renderedBy lists each of plan's Definitions followed by its fallbacks in
// definitions.AllPlatforms order. A fallback several platforms share, the
// same entry of the same stack from the same source, is listed once. A
// fallback's own Fallbacks is always nil, so one level is all there is.
// Without the fallbacks, content a consumer renders on a platform outside a
// narrowed winner's platforms is never hashed, and a candidate that changes
// only that content compares unchanged.
func renderedBy(plan *resolver.Plan) []renderedDef {
	type identity struct {
		url, ref, stack, entry string
		category               definitions.Category
		name                   string
	}
	var out []renderedDef
	for _, d := range plan.Definitions {
		out = append(out, renderedDef{PlannedDefinition: d})
		seen := map[identity]bool{}
		for _, p := range definitions.AllPlatforms {
			fb, ok := d.Fallbacks[p]
			if !ok {
				continue
			}
			id := identity{fb.SourceURL, fb.SourceRef, fb.StackName, fb.EntryPath, fb.Category, fb.Name}
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, renderedDef{PlannedDefinition: fb, fallbackFor: p})
		}
	}
	return out
}

func executableOf(d resolver.PlannedDefinition, reason execcontent.Reason) Executable {
	return Executable{Category: d.Category, Name: d.Name, Reason: reason, SourceURL: d.SourceURL, SourceRef: d.SourceRef}
}

// item is one hashed piece of content, with the Change it becomes when the
// two sides disagree about it.
type item struct {
	hash   string
	change Change
	// scripts hashes only the files that are not markdown or are executable.
	scripts string
}

// contentOf hashes what plan resolves from the sources in set: each
// Definition from them, the files its `copy` actions read, and each stack
// file read from them. Keys are side-independent, so the same piece of
// content has the same key at the locked commit and at the candidate.
//
// candidate marks the side a Bump would move to. A companion link render
// would refuse fails the hash there, so a candidate render cannot install is
// never proposed. On the locked side such a link is recorded by its target
// text alone: the content is already pinned, and moving off it is no reason
// to fail.
func contentOf(plan *resolver.Plan, prov *Provider, set map[srcKey]bool, candidate bool) (map[string]item, error) {
	out := map[string]item{}
	for _, r := range renderedBy(plan) {
		d := r.PlannedDefinition
		if !set[srcKey{URL: d.SourceURL, Ref: d.SourceRef}] {
			continue
		}
		// A fallback's keys carry the platform that renders it, so they
		// never collide with the winner's keys for the same name.
		qual := ""
		if r.fallbackFor != "" {
			qual = "fallback\x00" + string(r.fallbackFor) + "\x00"
		}
		h, err := hashDefinition(d, candidate)
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", d.Category.CategoryDir(), d.Name, err)
		}
		sh, err := scriptsOfDefinition(d, candidate)
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", d.Category.CategoryDir(), d.Name, err)
		}
		out["definition\x00"+qual+string(d.Category)+"\x00"+d.Name] = item{
			hash:    h,
			scripts: sh,
			change:  Change{Kind: ChangeDefinition, Category: d.Category, Name: d.Name},
		}
		for _, a := range d.Actions {
			if a.Copy == nil {
				continue
			}
			h, err := hashCopied(d.RepoFS, a.Copy.From, nil)
			if err != nil {
				return nil, fmt.Errorf("%s/%s copy from %q: %w", d.Category.CategoryDir(), d.Name, a.Copy.From, err)
			}
			sh, err := hashCopied(d.RepoFS, a.Copy.From, isScript)
			if err != nil {
				return nil, fmt.Errorf("%s/%s copy from %q: %w", d.Category.CategoryDir(), d.Name, a.Copy.From, err)
			}
			out["copy\x00"+qual+string(d.Category)+"\x00"+d.Name+"\x00"+a.Copy.From] = item{
				hash:    h,
				scripts: sh,
				change:  Change{Kind: ChangeCopy, Category: d.Category, Name: d.Name, Path: a.Copy.From},
			}
		}
	}
	for _, id := range plan.StackOrder {
		k, p, ok := stackFile(id, prov.requested)
		if !ok || !set[k] {
			continue
		}
		fsys := prov.resolved[k]
		if fsys == nil {
			continue
		}
		h, err := hashPath(fsys, p)
		if err != nil {
			return nil, fmt.Errorf("stack %s: %w", id, err)
		}
		out["stack\x00"+k.URL+"\x00"+p] = item{
			hash:   h,
			change: Change{Kind: ChangeStackFile, Path: p, SourceURL: k.URL},
		}
	}
	return out, nil
}

// stackFile reads the source key and in-repository path of a stack out of
// its resolver identifier. A stack reached by URL is `<repo>.git/<path>@<ref>`
// with the ref as written, which requested maps to the key it resolved to; a
// stack reached by a path from a fetched stack is `<repo>@<resolved ref>:<path>`.
// The root ("") and stacks in the consumer's tree ("local:…") come from no
// source.
func stackFile(id string, requested map[srcKey]srcKey) (srcKey, string, bool) {
	if id == "" || strings.HasPrefix(id, "local:") {
		return srcKey{}, "", false
	}
	if i := strings.Index(id, ".git/"); i >= 0 {
		rest := id[i+len(".git/"):]
		at := strings.LastIndexByte(rest, '@')
		if at < 0 {
			return srcKey{}, "", false
		}
		k, ok := requested[srcKey{URL: id[:i+len(".git")], Ref: rest[at+1:]}]
		return k, strings.TrimRight(rest[:at], "/"), ok
	}
	if i := strings.Index(id, ".git@"); i >= 0 {
		ref, p, ok := strings.Cut(id[i+len(".git@"):], ":")
		return srcKey{URL: id[:i+len(".git")], Ref: ref}, p, ok
	}
	return srcKey{}, "", false
}

// hashDefinition hashes a skill's or agent's whole bundle directory, or the
// single file any other Definition is. A companion link in a bundle is
// hashed as render reads it, by the file it resolves to; strict is whether a
// link render would refuse fails the hash (see bundleLinks).
func hashDefinition(d resolver.PlannedDefinition, strict bool) (string, error) {
	return hashDefinitionWith(d, nil, strict)
}

// scriptsOfDefinition hashes only the files of a Definition that isScript selects.
func scriptsOfDefinition(d resolver.PlannedDefinition, strict bool) (string, error) {
	return hashDefinitionWith(d, isScript, strict)
}

func hashDefinitionWith(d resolver.PlannedDefinition, keep func(string, fs.FileMode) bool, strict bool) (string, error) {
	if d.SourceFS == nil {
		return "", errors.New("no source filesystem")
	}
	if d.Category == definitions.CategorySkill || d.Category == definitions.CategoryAgent {
		companion := func(p string) bool { return p != d.EntryPath }
		return hashTreeLinks(d.SourceFS, ".", keep, bundleLinks(d, strict), companion)
	}
	return hashTree(d.SourceFS, d.EntryPath, keep)
}

// companionLink is what a link in a hashed tree contributes: the names and
// mode a keep function judges it by, and the writer of its record.
type companionLink struct {
	names []string
	mode  fs.FileMode
	write func(w io.Writer, rel string) error
}

// linkResolver describes the link at p in a hashed tree.
type linkResolver func(p string) (companionLink, error)

// bundleLinks resolves a companion link of d the way render does: with
// linkfs.Resolve in d.RepoFS at path.Join(d.SourceDir, p), reading only the
// canonical name it returns. The link is recorded by its target text and the
// canonical file's bytes, so a change to a file outside the bundle that a
// link names is a change of the bundle. keep judges it by both the link's own
// name, which is what render writes, and the canonical name, under the
// resolved file's mode: a script reached through a link named like markdown
// is still a script.
//
// When d has no RepoFS, or Resolve refuses the link, strict fails the hash,
// as render fails; otherwise the link is recorded by its target text alone and
// judged by its own name and mode.
func bundleLinks(d resolver.PlannedDefinition, strict bool) linkResolver {
	return func(p string) (companionLink, error) {
		var (
			canonical string
			info      fs.FileInfo
			err       = fmt.Errorf("%s is a symbolic link and the bundle has no repository to resolve it in", p)
		)
		if d.RepoFS != nil {
			canonical, info, err = linkfs.Resolve(d.RepoFS, path.Join(d.SourceDir, p))
		}
		if err != nil {
			if strict {
				return companionLink{}, fmt.Errorf("symbolic link %s: %w", p, err)
			}
			own, lerr := fs.Lstat(d.SourceFS, p)
			if lerr != nil {
				return companionLink{}, lerr
			}
			return companionLink{names: []string{p}, mode: own.Mode(), write: func(w io.Writer, rel string) error {
				return hashLink(w, d.SourceFS, p, rel)
			}}, nil
		}
		return companionLink{names: []string{p, canonical}, mode: info.Mode(), write: func(w io.Writer, rel string) error {
			return hashResolvedLink(w, d.SourceFS, d.RepoFS, p, rel, canonical, p != d.EntryPath)
		}}, nil
	}
}

// isScript reports a file that is not markdown, or that has an executable
// bit: the files a hook command or MCP server could run.
func isScript(name string, mode fs.FileMode) bool {
	return !strings.EqualFold(path.Ext(name), ".md") || mode&0o111 != 0
}

// missing is the hash of a path that does not exist, so content appearing or
// disappearing compares as a change rather than failing.
const missing = "missing"

// hashPath hashes the file at name, or every file under it, in lexical
// order, each with its path relative to name.
func hashPath(fsys fs.FS, name string) (string, error) {
	return hashTree(fsys, name, nil)
}

// hashCopied is hashTree for the source of a copy action, whose files render
// copies with their execute bits.
func hashCopied(fsys fs.FS, name string, keep func(string, fs.FileMode) bool) (string, error) {
	return hashTreeLinks(fsys, name, keep, nil, func(string) bool { return true })
}

// none is the hash of a tree in which keep selected no file.
const none = "none"

// hashTree is hashPath over only the files keep selects; a nil keep selects
// every file. A path with no selected file hashes to none. A link inside the
// tree is recorded by its target text and never followed. No execute bit is
// part of the hash.
func hashTree(fsys fs.FS, name string, keep func(string, fs.FileMode) bool) (string, error) {
	return hashTreeLinks(fsys, name, keep, nil, nil)
}

// hashTreeLinks is hashTree with each link inside the tree described by
// links, which a nil links leaves to hashLink. The execute bit of a file
// copied selects is part of the hash, since render copies it; a nil copied
// selects none.
func hashTreeLinks(fsys fs.FS, name string, keep func(string, fs.FileMode) bool, links linkResolver, copied func(string) bool) (string, error) {
	if fsys == nil {
		return missing, nil
	}
	name = path.Clean(name)
	info, err := lstatPath(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return missing, nil
	}
	if err != nil {
		return "", err
	}
	h := sha256.New()
	selected := false
	if !info.IsDir() {
		if keep != nil && !keep(name, info.Mode()) {
			return none, nil
		}
		if err := hashFile(h, fsys, name, ".", copied != nil && copied(name)); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	err = fs.WalkDir(fsys, name, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		if !e.Type().IsRegular() && e.Type()&fs.ModeSymlink == 0 {
			return fmt.Errorf("%s: not a regular file (%s)", p, e.Type())
		}
		rel := strings.TrimPrefix(p, name+"/")
		if name == "." {
			rel = p
		}
		if e.Type()&fs.ModeSymlink != 0 && links != nil {
			l, err := links(p)
			if err != nil {
				return err
			}
			if keep != nil && !slices.ContainsFunc(l.names, func(n string) bool { return keep(n, l.mode) }) {
				return nil
			}
			selected = true
			return l.write(h, rel)
		}
		if keep != nil {
			fi, err := e.Info()
			if err != nil {
				return err
			}
			if !keep(p, fi.Mode()) {
				return nil
			}
		}
		selected = true
		if e.Type()&fs.ModeSymlink != 0 {
			return hashLink(h, fsys, p, rel)
		}
		return hashFile(h, fsys, p, rel, copied != nil && copied(p))
	})
	if err != nil {
		return "", err
	}
	if keep != nil && !selected {
		return none, nil
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// maxHashedFile bounds how much of one file is read. Candidate content comes
// from an upstream tag nobody has vetted.
const maxHashedFile = 16 << 20

// lstatPath stats name without following a symlink in any component below
// fsys. A tree a Provider returns is already guarded from the repository
// root, so a link above a definition's directory is refused before this runs.
// It refuses a path that is, or passes through, anything but a regular file
// or directory; symlinks inside a directory are hashed by hashTree as links.
func lstatPath(fsys fs.FS, name string) (fs.FileInfo, error) {
	cur := "."
	info, err := fs.Lstat(fsys, cur)
	if err != nil {
		return nil, err
	}
	if name == "." {
		return info, nil
	}
	for _, part := range strings.Split(name, "/") {
		cur = path.Join(cur, part)
		info, err = fs.Lstat(fsys, cur)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s: symbolic links are not hashed", cur)
		}
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file (%s)", name, info.Mode().Type())
	}
	return info, nil
}

func hashFile(w io.Writer, fsys fs.FS, name, rel string, copied bool) error {
	raw, info, err := readHashed(fsys, name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\x00%t\x00%d\x00", rel, copied && hasExecuteBit(info), len(raw))
	if err == nil {
		_, err = w.Write(raw)
	}
	return err
}

// readHashed reads name whole, refusing a file over maxHashedFile, and returns
// what is known of the file.
func readHashed(fsys fs.FS, name string) (raw []byte, info fs.FileInfo, err error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err == nil {
		raw, err = io.ReadAll(io.LimitReader(f, maxHashedFile+1))
	}
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxHashedFile {
		return nil, nil, fmt.Errorf("%s: larger than %d bytes", name, maxHashedFile)
	}
	return raw, info, nil
}

func hasExecuteBit(info fs.FileInfo) bool { return info.Mode()&0o111 != 0 }

// hashLink hashes a symlink by its target text, never by what it points at, so
// a link in untrusted content can neither be read through nor escape the tree.
// The record is tagged so a link never collides with a file of the same bytes.
func hashLink(w io.Writer, fsys fs.FS, name, rel string) error {
	target, err := fs.ReadLink(fsys, name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\x00link\x00%d\x00%s", rel, len(target), target)
	return err
}

// hashResolvedLink hashes the link at name in fsys by its target text and the
// bytes of canonical in repo, the regular file linkfs.Resolve found for it, and
// its execute bit when render copies the link. The record is tagged apart from
// both a file and a link recorded by its target alone.
func hashResolvedLink(w io.Writer, fsys, repo fs.FS, name, rel, canonical string, copied bool) error {
	target, err := fs.ReadLink(fsys, name)
	if err != nil {
		return err
	}
	raw, info, err := readHashed(repo, canonical)
	if err != nil {
		return fmt.Errorf("symbolic link %s: %w", name, err)
	}
	_, err = fmt.Fprintf(w, "%s\x00resolved\x00%d\x00%s\x00%t\x00%d\x00", rel, len(target), target, copied && hasExecuteBit(info), len(raw))
	if err == nil {
		_, err = w.Write(raw)
	}
	return err
}

// diff lists, in key order, the content the two sides disagree about.
func diff(before, after map[string]item) []Change {
	keys := make([]string, 0, len(before)+len(after))
	for k := range before {
		keys = append(keys, k)
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []Change
	for _, k := range keys {
		b, inBefore := before[k]
		a, inAfter := after[k]
		switch {
		case !inAfter:
			c := b.change
			c.Op = ChangeRemoved
			out = append(out, c)
		case !inBefore:
			c := a.change
			c.Op = ChangeAdded
			c.Script = a.scripts != none && a.scripts != missing
			out = append(out, c)
		case a.hash != b.hash:
			c := a.change
			c.Op = ChangeModified
			c.Script = a.scripts != b.scripts
			out = append(out, c)
		}
	}
	return out
}

// ReasonScriptContent marks a Definition whose changed bundle or copied
// files include a file that is not markdown or that is executable: a hook
// command or MCP server can run it, and no Definition's own detection sees it.
const ReasonScriptContent execcontent.Reason = "script-content"

// executableChanged lists the executable Definitions on the candidate side
// whose own files or copied files changed or are new, and the Definitions
// whose changed bundle or copied files include a script. A non-markdown file
// is only a candidate for being run, so the second kind is a conservative
// guess.
func executableChanged(cand *resolver.Plan, changes []Change) []Executable {
	touched := map[DefinitionRef]bool{}
	scripts := map[DefinitionRef]bool{}
	for _, c := range changes {
		if c.Op != ChangeRemoved && (c.Kind == ChangeDefinition || c.Kind == ChangeCopy) {
			ref := DefinitionRef{Category: c.Category, Name: c.Name}
			touched[ref] = true
			scripts[ref] = scripts[ref] || c.Script
		}
	}
	var out []Executable
	for _, r := range renderedBy(cand) {
		d := r.PlannedDefinition
		ref := DefinitionRef{Category: d.Category, Name: d.Name}
		if !touched[ref] {
			continue
		}
		if reason, ok := execcontent.Detect(d.Definition); ok {
			out = appendNewExecutable(out, executableOf(d, reason))
		} else if scripts[ref] {
			out = appendNewExecutable(out, executableOf(d, ReasonScriptContent))
		}
	}
	return out
}

// shadowed lists the Definitions the Pin's source loses an override with on
// either side, keyed per plan by the ref the Pin resolves to there. A loss to
// another entry of the Pin's own source at that ref is not shadowing: the
// Pin still provides the winner.
func shadowed(url string, plans map[*resolver.Plan]string) []DefinitionRef {
	seen := map[DefinitionRef]bool{}
	for plan, ref := range plans {
		for _, d := range plan.Diagnostics {
			if d.Kind != resolver.DiagOverride || d.SourceURL != url {
				continue
			}
			r := DefinitionRef{Category: d.Category, Name: d.Name}
			if winnerFrom(plan, r, url, ref) {
				continue
			}
			seen[r] = true
		}
	}
	out := make([]DefinitionRef, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b DefinitionRef) int {
		return cmp.Or(strings.Compare(string(a.Category), string(b.Category)), strings.Compare(a.Name, b.Name))
	})
	return out
}

// winnerFrom reports whether the source url at ref still provides r on some
// platform: as its winner, or as a fallback a narrowed winner displaced.
func winnerFrom(plan *resolver.Plan, r DefinitionRef, url, ref string) bool {
	for _, d := range renderedBy(plan) {
		if d.Category == r.Category && d.Name == r.Name && d.SourceURL == url && d.SourceRef == ref {
			return true
		}
	}
	return false
}

// origins lists, sorted, the stacks that reference the Pin at its locked
// ref: the stack whose `extends:` or entry first pulled the source in
// (resolver.DiagImplicitSource), the stack listing each Definition loaded
// from it by URL, and the root when the root file names it directly.
//
// DiagImplicitSource names a url without a ref, so it is used only when the
// url has a single lock row; it is emitted only for the first reference,
// which is why the references of the root and of every local stack are read
// from their files as well.
func origins(req Request, locked *Base, base *resolver.Plan, prov *Provider) []string {
	move := req.Move
	pinKey := srcKey{URL: move.URL, Ref: move.Ref}
	set := map[string]bool{}
	rows := 0
	count := req.Lock
	if req.Consumer != nil && slices.ContainsFunc(req.Consumer.Sources, func(s lockfile.ResolvedSource) bool {
		return s.URL == move.URL && s.Ref == move.Ref
	}) {
		count = req.Consumer
	}
	if count != nil {
		for _, s := range count.Sources {
			if s.URL == move.URL {
				rows++
			}
		}
	}
	for _, d := range base.Diagnostics {
		if d.Kind == resolver.DiagImplicitSource && d.SourceURL == move.URL && rows == 1 {
			set[d.StackName] = true
		}
	}
	for _, r := range renderedBy(base) {
		d := r.PlannedDefinition
		if d.SourceURL != move.URL || d.SourceRef != move.Ref {
			continue
		}
		if k, _, ok := stackFile(d.StackName, prov.requested); ok && k == pinKey {
			continue
		}
		set[d.StackName] = true
	}
	// A reference naming no ref is to the row count answers it with.
	names := func(r srcKey) bool {
		if r.Ref == "" {
			row, _ := count.Lookup(r.URL, "")
			r.Ref = row.Ref
		}
		return r.URL == move.URL && r.Ref == move.Ref
	}
	for _, r := range rootRefs(req.Root) {
		if names(r) {
			set[""] = true
		}
	}
	for _, id := range base.StackOrder {
		p, ok := strings.CutPrefix(id, "local:")
		if !ok || req.Root.FS == nil {
			continue
		}
		for _, r := range locked.localRefs(req.Root.FS, p) {
			if names(r) {
				set[id] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for o := range set {
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

// rootRefs lists the repository url and written ref of every URL reference
// the root file itself makes.
func rootRefs(r Root) []srcKey {
	switch {
	case r.Entry != nil:
		var out []srcKey
		for _, e := range r.Entry.Stacks {
			if e.Kind == stack.RefURL {
				out = append(out, repoKey(e.URL, e.Ref))
			}
		}
		return out
	case r.Stack != nil:
		return stackRefs(r.Stack)
	}
	return nil
}

// repoKey is the repository url, cut at the `.git/` boundary, and written ref
// of a URL reference.
func repoKey(url, ref string) srcKey {
	if i := strings.Index(url, ".git/"); i >= 0 {
		url = url[:i+len(".git")]
	}
	return srcKey{URL: url, Ref: ref}
}

// stackRefs lists the repository url and written ref of every URL a stack
// file names in its `extends:` and per-category entries.
func stackRefs(st *stack.Stack) []srcKey {
	var out []srcKey
	for _, e := range st.Extends {
		if e.Kind == stack.RefURL {
			out = append(out, repoKey(e.URL, e.Ref))
		}
	}
	for _, cat := range definitions.AllCategories {
		for _, e := range st.EntriesFor(cat) {
			if e.Kind == stack.RefURL {
				out = append(out, repoKey(e.URL, e.Ref))
			}
		}
	}
	return out
}

// isOwnStack reports whether a stack identifier names the root or a stack
// in the consumer's own tree.
func isOwnStack(id string) bool {
	return id == "" || strings.HasPrefix(id, "local:")
}
