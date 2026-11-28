package pack

import (
	"errors"
	"fmt"
	"slices"
)

var staticProvider = provider{
	name:      staticName,
	manifests: []string{"index.html"},
	detect: func(f *Facts) Role {
		if f.Has("index.html") {
			return Fallback
		}
		return 0
	},
	plan: func(f *Facts, _ []string) ([]Stage, Runtime, error) {
		rt, err := staticRuntime(f, Copy{Src: []string{"."}, Dst: "/srv/", Exclude: siteExcludes}, false)
		if f.Has(".well-known") {
			rt.Copies = append(rt.Copies, Copy{Src: []string{".well-known"}, Dst: "/srv/.well-known/"})
		}
		return nil, rt, err
	},
}

// Caddy serves every file in /srv, so dotfiles such as .env and the files terril reads stay out.
// .well-known is a dotfile folder that sites publish on purpose.
var siteExcludes = append(slices.Clone(sourceExcludes), "**/.*", "terril.toml", "Procfile")

// pin: datasource=docker depName=caddy
const caddyVersion = "2.11-alpine"

// Admin and automatic HTTPS are off because the container sits behind a proxy.
const caddyGlobal = "\tadmin off\n\tauto_https off\n"

const caddyEncode = "\tencode zstd gzip\n"

// Caddy writes its config and certificate state under these, and HOME isn't writable by UID 1000
// in every image.
var caddyEnv = []Env{{"XDG_CONFIG_HOME", "/tmp/caddy"}, {"XDG_DATA_HOME", "/tmp/caddy"}}

const caddyfile = "{\n" + caddyGlobal + `}

:{$PORT} {
	root * /srv
` + caddyEncode + `%s	file_server
}
`

func staticRuntime(f *Facts, site Copy, spa bool) (Runtime, error) {
	if len(f.Config.Packages) > 0 {
		return Runtime{}, errors.New("static sites run on a distroless image, which has no apt; remove packages from terril.toml")
	}
	if f.Start != "" {
		return Runtime{}, errors.New("static sites run on a distroless image, which has no shell for a start command; remove start from terril.toml, or the web: line from the Procfile")
	}
	fallback := ""
	if spa {
		fallback = "\ttry_files {path} /index.html\n"
	}
	// Caddy's binary is static, so it needs no OS from its Alpine image.
	return Runtime{
		From:    "gcr.io/distroless/static-debian13",
		Workdir: "/srv",
		Env:     slices.Clone(caddyEnv),
		Files:   []File{{Path: "/etc/caddy/Caddyfile", Content: fmt.Sprintf(caddyfile, fallback)}},
		Copies: []Copy{
			{From: fromImage("caddy:" + caddyVersion), Src: []string{"/usr/bin/caddy"}, Dst: "/usr/bin/caddy", RootOwned: true},
			site,
		},
		Cmd: Cmd{"caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"},
	}, nil
}
