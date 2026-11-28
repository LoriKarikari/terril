package pack

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type Role uint8

const (
	Primary Role = 1 << iota
	Assets
	// Fallback runs the app when no provider has the Primary role.
	Fallback
)

func primaryIf(detected bool) Role {
	if detected {
		return Primary
	}
	return 0
}

// Code names providers by these constants, so a typo fails to compile instead of matching nothing.
type providerName string

const (
	nodeName   providerName = "node"
	pythonName providerName = "python"
	rubyName   providerName = "ruby"
	phpName    providerName = "php"
	dotnetName providerName = "dotnet"
	rustName   providerName = "rust"
	goName     providerName = "go"
	staticName providerName = "static"
)

type provider struct {
	name providerName
	// The files that make a provider detect an app, named in the errors when none of them exist.
	manifests  []string
	detect     func(*Facts) Role
	plan       func(f *Facts, assetStages []string) ([]Stage, Runtime, error)
	assetStage func(f *Facts, name string) (Stage, error)
	runtime    *runtime
}

type runtime struct {
	versions *runtimeVersions
	version  func(*Facts) (string, error)
}

var providers = []provider{goProvider, rustProvider, pythonProvider, rubyProvider, phpProvider, dotnetProvider, nodeProvider, staticProvider}

func New(f *Facts, forceProvider string, today time.Time) (*Plan, error) {
	f.today = today
	roles := map[providerName]Role{}
	for _, p := range providers {
		roles[p.name] = p.detect(f)
	}

	if forceProvider == "" {
		forceProvider = f.Config.Provider
	}
	primary, err := pickPrimary(roles, forceProvider)
	if err != nil {
		return nil, err
	}
	if err := f.problems[primary.name]; err != nil {
		return nil, err
	}

	plan := &Plan{Provider: string(primary.name)}
	if plan.Context, err = buildContext(f, primary, roles); err != nil {
		return nil, err
	}
	var assetNames []string
	for _, p := range withRole(roles, Assets) {
		if p.name == primary.name {
			continue
		}
		if err := f.problems[p.name]; err != nil {
			return nil, err
		}
		name := "assets-" + string(p.name)
		s, err := p.assetStage(f, name)
		if err != nil {
			return nil, err
		}
		plan.Assets = append(plan.Assets, string(p.name))
		plan.Stages = append(plan.Stages, s)
		assetNames = append(assetNames, name)
	}

	stages, rt, err := primary.plan(f, assetNames)
	if err != nil {
		return nil, err
	}
	plan.Stages = append(plan.Stages, stages...)
	plan.Runtime = rt
	if plan.Warnings, err = endOfLifeWarnings(f, primary, plan.Assets); err != nil {
		return nil, err
	}
	applyConfig(f, plan)
	return plan, nil
}

// The build context is the workspace root when the app is a workspace member.
func buildContext(f *Facts, primary provider, roles map[providerName]Role) (string, error) {
	if f.Workspace != nil {
		if primary.name != nodeName {
			return "", fmt.Errorf("%s is in the JS workspace at %s, but builds as %s; workspaces only support node apps", f.Dir, f.Workspace.Root, primary.name)
		}
		return f.Workspace.Root, nil
	}
	if ws := f.UvWorkspace; ws != nil {
		if primary.name != pythonName {
			return "", fmt.Errorf("%s is in the uv workspace at %s, but builds as %s", f.Dir, ws.Root, primary.name)
		}
		if roles[nodeName]&Assets != 0 {
			return "", fmt.Errorf("%s builds Node assets, which terril doesn't support inside a uv workspace yet", f.Dir)
		}
		return ws.Root, nil
	}
	return f.Dir, nil
}

func endOfLifeWarnings(f *Facts, primary provider, assets []string) ([]Warning, error) {
	var warnings []Warning
	for _, p := range providers {
		if p.runtime == nil || p.name != primary.name && !slices.Contains(assets, string(p.name)) {
			continue
		}
		v, err := p.runtime.version(f)
		if err != nil {
			return nil, err
		}
		if w := p.runtime.versions.warning(v, f.today); w != "" {
			warnings = append(warnings, Warning{RuntimeEndOfLife, w})
		}
	}
	return warnings, nil
}

// applyConfig applies the start command and the apt packages from terril.toml.
func applyConfig(f *Facts, plan *Plan) {
	if f.Start != "" {
		plan.Runtime.Cmd = Cmd{"sh", "-c", f.Start}
	}
	if build := slices.Concat(f.Config.Packages, f.Config.BuildPackages); len(build) > 0 {
		// scratch has no apt, and a stage built from another stage already has the packages.
		for i, s := range plan.Stages {
			if s.From.pulls() {
				plan.Stages[i].Steps = append([]Step{aptInstall(build)}, s.Steps...)
			}
		}
	}
	plan.Runtime.Packages = f.Config.Packages
	// Distroless, python and ruby images ship CA certificates, and the trixie-slim images of
	// Debian and Node don't, so a start command or a package must not cost the app its TLS calls.
	if strings.HasSuffix(plan.Runtime.From, "trixie-slim") && !slices.Contains(plan.Runtime.Packages, "ca-certificates") {
		plan.Runtime.Packages = append([]string{"ca-certificates"}, plan.Runtime.Packages...)
	}
}

// Distroless images have no shell for a custom start command and no apt for packages.
func (f *Facts) needsDebianRuntime() bool {
	return f.Start != "" || len(f.Config.Packages) > 0
}

func pickPrimary(roles map[providerName]Role, force string) (provider, error) {
	if force != "" {
		for _, p := range providers {
			if string(p.name) == force {
				if roles[p.name] == 0 {
					return provider{}, fmt.Errorf("no %s found; can't build this app as %s", orList(p.manifests), p.name)
				}
				return p, nil
			}
		}
		return provider{}, fmt.Errorf("unknown provider %q (have: %s)", force, strings.Join(providerNames(), ", "))
	}

	candidates := withRole(roles, Primary)
	if len(candidates) == 0 {
		candidates = withRole(roles, Fallback)
	}
	// So a Python app with a package.json runs as Python, with Node building its assets.
	if slices.ContainsFunc(candidates, func(p provider) bool { return roles[p.name]&Assets == 0 }) {
		candidates = slices.DeleteFunc(candidates, func(p provider) bool { return roles[p.name]&Assets != 0 })
	}

	switch len(candidates) {
	case 0:
		var manifests []string
		for _, p := range providers {
			manifests = append(manifests, p.manifests...)
		}
		return provider{}, fmt.Errorf("no %s found; don't know how to build this app", orList(manifests))
	case 1:
		return candidates[0], nil
	}
	var names []string
	for _, p := range candidates {
		names = append(names, string(p.name))
	}
	if len(names) == 2 {
		return provider{}, fmt.Errorf("both %s can run this app; pick one with --provider %s",
			strings.Join(names, " and "), strings.Join(names, "|"))
	}
	return provider{}, fmt.Errorf("several providers can run this app (%s); pick one with --provider %s",
		strings.Join(names, ", "), strings.Join(names, "|"))
}

func orList(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

func providerNames() []string {
	var names []string
	for _, p := range providers {
		names = append(names, string(p.name))
	}
	return names
}

func withRole(roles map[providerName]Role, r Role) []provider {
	var ps []provider
	for _, p := range providers {
		if roles[p.name]&r != 0 {
			ps = append(ps, p)
		}
	}
	return ps
}
