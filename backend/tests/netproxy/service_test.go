package netproxy_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/store"
)

type rig struct {
	svc     *netproxy.Service
	prefs   *settings.Service
	repo    *store.Settings
	secrets *secret.Memory
	now     *time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	r := &rig{repo: db.Settings(), secrets: secret.NewMemory(), now: &now}
	clock := func() time.Time { return *r.now }
	r.prefs = settings.New(r.repo, clock)
	r.svc = netproxy.New(r.prefs, r.secrets, clock)
	return r
}

func ptr[T any](v T) *T { return &v }

func TestDefaultsAndUpdate(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	v, err := r.svc.View(ctx)
	if err != nil || v.Mode != netproxy.System || v.Host != "" || v.Port != 0 || v.HasPassword {
		t.Fatalf("defaults: %+v %v", v, err)
	}
	v, err = r.svc.Update(ctx, netproxy.Update{Mode: ptr(netproxy.Manual), Host: ptr(" proxy.corp.test "), Port: ptr(3128),
		User: ptr("alice"), Bypass: ptr("*.corp.test,10.0.0.0/8"), Password: ptr(domain.Secret("p@ss w/rd"))})
	if err != nil || v.Mode != netproxy.Manual || v.Host != "proxy.corp.test" || v.Port != 3128 || v.User != "alice" ||
		v.Bypass != "*.corp.test, 10.0.0.0/8" || !v.HasPassword {
		t.Fatalf("%+v %v", v, err)
	}
	cfg, err := r.svc.Load(ctx)
	if err != nil || cfg.Password.Reveal() != "p@ss w/rd" || len(cfg.Bypass) != 2 {
		t.Fatalf("%+v %v", cfg, err)
	}

	// The password is in the secret store and nowhere else: not in any stored setting, not in any view.
	pw, err := r.secrets.Get(netproxy.PasswordRef)
	if err != nil || pw.Reveal() != "p@ss w/rd" {
		t.Fatalf("secret store: %v", err)
	}
	all, _ := r.prefs.List(ctx)
	for _, e := range all {
		if strings.Contains(e.Value, "p@ss") {
			t.Fatalf("%s holds the password", e.Name)
		}
	}
	for _, key := range []string{"proxy.mode", "proxy.host", "proxy.port", "proxy.user", "proxy.bypass", "proxy.password"} {
		raw, err := r.repo.Get(ctx, key)
		if err == nil && strings.Contains(raw, "p@ss") {
			t.Fatalf("%s: %s", key, raw)
		}
	}
	if _, err := r.prefs.Get(ctx, "proxy.password"); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("proxy.password must not be a settings key: %v", err)
	}

	// Leaving the password out keeps it; ClearPassword removes it; no user means no password is kept.
	if v, err = r.svc.Update(ctx, netproxy.Update{Port: ptr(8080)}); err != nil || v.Port != 8080 || !v.HasPassword {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = r.svc.Update(ctx, netproxy.Update{ClearPassword: true}); err != nil || v.HasPassword {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err = r.svc.Update(ctx, netproxy.Update{Password: ptr(domain.Secret("x")), ClearPassword: true}); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("both: %v", err)
	}
	if _, err = r.svc.Update(ctx, netproxy.Update{Password: ptr(domain.Secret("again"))}); err != nil {
		t.Fatal(err)
	}
	if v, err = r.svc.Update(ctx, netproxy.Update{User: ptr("")}); err != nil || v.HasPassword {
		t.Fatalf("a proxy without a user keeps no password: %+v %v", v, err)
	}
}

func TestAWrongUpdateChangesNothing(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	if _, err := r.svc.Update(ctx, netproxy.Update{Mode: ptr(netproxy.Manual), Host: ptr("p"), Port: ptr(3128)}); err != nil {
		t.Fatal(err)
	}
	for name, u := range map[string]netproxy.Update{
		"port range":    {Port: ptr(70000)},
		"host with url": {Host: ptr("http://p")},
		"empty host":    {Host: ptr("")},
		"bad mode":      {Mode: ptr(netproxy.Mode("pac"))},
		"password only": {Password: ptr(domain.Secret("x"))}, // no user to use it with
		"empty secret":  {User: ptr("u"), Password: ptr(domain.Secret(""))},
	} {
		if _, err := r.svc.Update(ctx, u); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	v, _ := r.svc.View(ctx)
	if v.Mode != netproxy.Manual || v.Host != "p" || v.Port != 3128 || v.User != "" || v.HasPassword {
		t.Fatalf("a refused update changed the setting: %+v", v)
	}
}

func TestSourceIsCachedButSeesLaterChanges(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	if _, err := r.svc.Update(ctx, netproxy.Update{Mode: ptr(netproxy.Off)}); err != nil {
		t.Fatal(err)
	}
	if c, err := r.svc.Source(); err != nil || c.Mode != netproxy.Off {
		t.Fatalf("%+v %v", c, err)
	}
	// Another process (the CLI) changes the setting behind the service's back.
	if _, err := r.prefs.Set(ctx, "proxy.mode", "system"); err != nil {
		t.Fatal(err)
	}
	if c, _ := r.svc.Source(); c.Mode != netproxy.Off {
		t.Fatal("expected the cached value within 5 seconds")
	}
	*r.now = r.now.Add(6 * time.Second)
	if c, _ := r.svc.Source(); c.Mode != netproxy.System {
		t.Fatalf("expected the new value after the cache expired: %+v", c)
	}
	// A change made through the service is seen at once.
	if _, err := r.svc.Update(ctx, netproxy.Update{Mode: ptr(netproxy.Off)}); err != nil {
		t.Fatal(err)
	}
	if c, _ := r.svc.Source(); c.Mode != netproxy.Off {
		t.Fatalf("%+v", c)
	}
}

func TestSettingKeysValidateOneByOne(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	for key, bad := range map[string]string{"proxy.mode": "pac", "proxy.port": "99999", "proxy.host": "a b/c", "proxy.bypass": "a;b"} {
		if _, err := r.prefs.Set(ctx, key, bad); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s=%q: %v", key, bad, err)
		}
	}
	long := strings.Repeat("a.example.test,", 100) // 1500 bytes: more than a normal text setting, allowed for the bypass list
	if _, err := r.prefs.Set(ctx, "proxy.bypass", long); err != nil {
		t.Fatal(err)
	}
	if _, err := r.prefs.Set(ctx, "proxy.user", strings.Repeat("u", 201)); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("user too long: %v", err)
	}
}

// Two data folders share one keychain. A throwaway folder that clears its proxy user must not touch the password of
// the folder that owns it.
func TestPasswordIsKeptPerDataFolder(t *testing.T) {
	ctx := context.Background()
	shared := secret.NewMemory()
	open := func(scope string) *netproxy.Service {
		db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return netproxy.New(settings.New(db.Settings(), time.Now), shared, time.Now).WithScope(scope)
	}
	owner, other := open("owner"), open("throwaway")
	if _, err := owner.Update(ctx, netproxy.Update{Mode: ptr(netproxy.Manual), Host: ptr("proxy.corp.test"), Port: ptr(3128),
		User: ptr("alice"), Password: ptr(domain.Secret("owner-pw"))}); err != nil {
		t.Fatal(err)
	}
	// the throwaway folder sets, clears and unsets its own
	if _, err := other.Update(ctx, netproxy.Update{User: ptr("")}); err != nil {
		t.Fatal(err)
	}
	if err := other.SetPassword("other-pw"); err != nil {
		t.Fatal(err)
	}
	if err := other.ClearPassword(); err != nil {
		t.Fatal(err)
	}
	if has, _ := other.HasPassword(); has {
		t.Fatal("the throwaway folder still has a password after clearing it")
	}
	cfg, err := owner.Load(ctx)
	if err != nil || cfg.Password.Reveal() != "owner-pw" {
		t.Fatalf("the owner's password was changed by another data folder: %+v %v", cfg, err)
	}
}

// A data folder from before the scoped reference keeps working: its password is adopted once, and the old entry stays.
func TestLegacyPasswordIsAdoptedOnce(t *testing.T) {
	ctx := context.Background()
	shared := secret.NewMemory()
	if err := shared.Set(netproxy.PasswordRef, "legacy-pw"); err != nil {
		t.Fatal(err)
	}
	open := func(user string) *netproxy.Service {
		db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		prefs := settings.New(db.Settings(), time.Now)
		for k, v := range map[string]string{"proxy.mode": "manual", "proxy.host": "proxy.corp.test", "proxy.port": "3128", "proxy.user": user} {
			if _, err := prefs.Set(ctx, k, v); err != nil {
				t.Fatal(err)
			}
		}
		return netproxy.New(prefs, shared, time.Now).WithScope("new")
	}
	// no proxy user: a throwaway folder takes nothing
	if err := open("").AdoptLegacyPassword(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := shared.Get(netproxy.PasswordRef + "/new"); err == nil {
		t.Fatal("a folder without a proxy user took the shared password")
	}
	old := open("alice")
	if err := old.AdoptLegacyPassword(ctx); err != nil {
		t.Fatal(err)
	}
	if cfg, err := old.Load(ctx); err != nil || cfg.Password.Reveal() != "legacy-pw" {
		t.Fatalf("the adopted password: %+v %v", cfg, err)
	}
	if err := old.ClearPassword(); err != nil {
		t.Fatal(err)
	}
	if has, _ := old.HasPassword(); has {
		t.Fatal("a cleared password came back from the old entry")
	}
	if pw, err := shared.Get(netproxy.PasswordRef); err != nil || pw.Reveal() != "legacy-pw" {
		t.Fatalf("the old entry may belong to another folder and must stay: %v", err)
	}
}
