package netproxy_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/secret"
)

// Two data folders on one machine share the keychain. Each keeps its own proxy password, a folder keeps it across
// restarts, and clearing the proxy user in a throwaway folder leaves the other's password alone.
func TestAppKeepsTheProxyPasswordPerDataFolder(t *testing.T) {
	ctx := context.Background()
	shared := secret.NewMemory()
	open := func(home string) *app.App {
		a, err := app.OpenWith(ctx, app.Options{Home: home, Secrets: shared})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close() })
		return a
	}
	ownerHome, throwaway := t.TempDir(), t.TempDir()
	owner := open(ownerHome)
	if _, err := owner.Proxy.Update(ctx, netproxy.Update{Mode: ptr(netproxy.Manual), Host: ptr("proxy.corp.test"), Port: ptr(3128),
		User: ptr("alice"), Password: ptr(domain.Secret("owner-pw"))}); err != nil {
		t.Fatal(err)
	}
	if _, err := open(throwaway).Proxy.Update(ctx, netproxy.Update{User: ptr("")}); err != nil {
		t.Fatal(err)
	}
	_ = owner.Close()
	again := open(ownerHome) // a restart finds the same data folder id
	if cfg, err := again.Proxy.Load(ctx); err != nil || cfg.Password.Reveal() != "owner-pw" {
		t.Fatalf("the owner's password after a throwaway folder cleared its own: %+v %v", cfg, err)
	}
}
