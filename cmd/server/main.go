// Command server runs caffeine.
//
//	server               serve on LISTEN_ADDR
//	server -healthcheck  probe the running server (the container healthcheck)
//	server -routes       print every route and its access level
//	server -caddy        print the Caddy snippet generated from the routes
//	server -connections  print design-docs/connections.md from app.yaml
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uppertoe/vps-app-kit/router"
	"github.com/uppertoe/vps-app-kit/serve"
	"github.com/uppertoe/vps-app-kit/sqlitex"

	app "github.com/uppertoe/caffeination-go"
	"github.com/uppertoe/caffeination-go/brand"
	"github.com/uppertoe/caffeination-go/internal/config"
	"github.com/uppertoe/caffeination-go/internal/store"
	"github.com/uppertoe/caffeination-go/internal/web"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the running server and exit")
	routes := flag.Bool("routes", false, "print the routes and exit")
	caddy := flag.Bool("caddy", false, "print the generated Caddy snippet and exit")
	connections := flag.Bool("connections", false, "print the connections page and exit")
	flag.Parse()

	if *healthcheck {
		serve.Healthcheck(envOr("LISTEN_ADDR", ":8080"))
	}
	m, err := app.Manifest()
	if err != nil {
		fatal(err)
	}
	if *connections {
		fmt.Print(m.ConnectionsPage())
		return
	}
	b, err := brand.Load()
	if err != nil {
		fatal(err)
	}

	if *routes || *caddy {
		// The route list needs no database or settings.
		srv, err := web.New(web.Deps{Config: config.Config{PublicURL: "https://generate.invalid"},
			Site: web.NewSite(m.Title, "", b.Organisation, b.ContactEmail)})
		if err != nil {
			fatal(err)
		}
		rt := srv.Routes()
		if *routes {
			fmt.Print(rt.Table())
			return
		}
		roles := make([]router.RoleDecl, 0, len(m.Roles))
		for _, r := range m.Roles {
			roles = append(roles, router.RoleDecl{Name: r.Name, Label: r.Label, Card: r.Card})
		}
		pages := make([]router.CardPage, 0, len(m.CardPages))
		for _, p := range m.CardPages {
			pages = append(pages, router.CardPage{Path: p.Path, Label: p.Label})
		}
		out, err := rt.Caddy(router.Site{Name: m.Name, Host: m.SiteHost(), Port: m.Port,
			MemberGroups: m.Members, Label: m.Title, Roles: roles, CardPages: pages})
		if err != nil {
			fatal(err)
		}
		fmt.Print(out)
		return
	}

	log := serve.Logger()
	cfg, err := config.Load()
	if err != nil {
		fatal(err)
	}
	// Each server names its own organisation and contact; brand.yaml's are
	// the fallback.
	org, contact := cfg.Organisation, cfg.ContactEmail
	if org == "" {
		org = b.Organisation
	}
	if contact == "" {
		contact = b.ContactEmail
	}
	if cfg.DeviceKey == "" {
		if cfg.DeviceKey, err = keptDeviceKey(filepath.Join(filepath.Dir(cfg.SQLitePath), "device.key")); err != nil {
			fatal(err)
		}
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.SQLitePath)
	if err != nil {
		fatal(err)
	}
	defer st.Close()

	snapCtx, stopSnapshots := context.WithCancel(ctx)
	defer stopSnapshots()
	go snapshotLoop(snapCtx, log, st.Path(), cfg.SnapshotPath)

	srv, err := web.New(web.Deps{Config: cfg, Store: st, Log: log,
		Site: web.NewSite(cfg.AppName, cfg.Tagline, org, contact)})
	if err != nil {
		fatal(err)
	}
	if err := serve.Run(log, cfg.ListenAddr, srv.Handler()); err != nil {
		fatal(err)
	}
}

// snapshotLoop writes the hourly copy the backup reads.
func snapshotLoop(ctx context.Context, log *slog.Logger, dbPath, dest string) {
	sqlitex.SnapshotEvery(ctx, dbPath, dest, time.Hour, func(err error) {
		log.Error("snapshot failed", "err", err)
	})
}

// keptDeviceKey reads the device-cookie key kept at path, making it the
// first time: 32 random bytes as hex, readable by the app's user only. It is
// kept on the data volume, so that restarts and new images sign no device
// out, and outside the snapshot folder, so that backups do not carry it.
func keptDeviceKey(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if k := strings.TrimSpace(string(b)); len(k) >= 32 {
			return k, nil
		}
		return "", fmt.Errorf("%s holds no usable key; delete it to make a new one", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	k := hex.EncodeToString(raw)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("keeping a device key at %s: %w", path, err)
	}
	if _, err := f.WriteString(k + "\n"); err != nil {
		f.Close()
		return "", err
	}
	return k, f.Close()
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "caffeine:", err)
	os.Exit(1)
}
