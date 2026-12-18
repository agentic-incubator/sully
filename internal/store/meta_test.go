package store

import (
	"testing"
	"time"
)

func TestMetaIsASmallSettingsStore(t *testing.T) {
	f := newFixture(t)
	if got, err := f.Meta(ctx, MetaFilingSince); got != "" || err != nil {
		t.Fatalf("a setting never written = %q, %v; want empty", got, err)
	}
	since := t0.Format(time.RFC3339)
	if err := f.SetMeta(ctx, MetaFilingSince, since); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Meta(ctx, MetaFilingSince); got != since || err != nil {
		t.Errorf("Meta = %q, %v; want %q", got, err, since)
	}
	if err := f.SetMeta(ctx, MetaFilingSince, "later"); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Meta(ctx, MetaFilingSince); got != "later" {
		t.Errorf("a second SetMeta must replace the value, got %q", got)
	}
	if got, _ := f.Meta(ctx, "something_else"); got != "" {
		t.Errorf("another key = %q, want empty", got)
	}
	if err := f.SetMeta(ctx, " ", "x"); err == nil {
		t.Error("a setting with no name must be refused")
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM meta WHERE key <> ?`, MetaInboxSince); n != 1 {
		t.Errorf("%d rows in meta besides %s, want 1", n, MetaInboxSince)
	}
	// Forgetting everything is about mail: when sully started on this computer stays known.
	if _, err := f.Forget(ctx, ForgetFilter{All: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Meta(ctx, MetaFilingSince); got != "later" {
		t.Errorf("after forgetting everything the setting is %q", got)
	}
}
