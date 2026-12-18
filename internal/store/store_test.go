package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustCreateApp(t *testing.T, s *Store, slug string) *App {
	t.Helper()
	a := &App{Slug: slug, Name: slug, APIKey: "upd_" + slug, Active: true}
	if err := s.CreateApp(a); err != nil {
		t.Fatalf("CreateApp(%s): %v", slug, err)
	}
	return a
}

func TestAppCRUD(t *testing.T) {
	s := newTestStore(t)
	a := mustCreateApp(t, s, "hris-desktop")
	if a.ID == 0 {
		t.Fatal("expected assigned ID")
	}

	bySlug, err := s.GetAppBySlug("hris-desktop")
	if err != nil || bySlug.ID != a.ID {
		t.Fatalf("GetAppBySlug: %+v, %v", bySlug, err)
	}
	byID, err := s.GetAppByID(a.ID)
	if err != nil || byID.Slug != "hris-desktop" {
		t.Fatalf("GetAppByID: %+v, %v", byID, err)
	}
	dup := &App{Slug: "hris-desktop", Name: "dup", APIKey: "k", Active: true}
	if err := s.CreateApp(dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate slug err = %v, want ErrConflict", err)
	}
	if _, err := s.GetAppBySlug("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing slug err = %v, want ErrNotFound", err)
	}

	byID.Name = "HRIS Baru"
	byID.Description = "desc"
	byID.Public = true
	byID.Active = false
	byID.APIKey = "upd_new"
	byID.Slug = "hris-baru"
	if err := s.UpdateApp(byID); err != nil {
		t.Fatalf("UpdateApp: %v", err)
	}
	got, err := s.GetAppBySlug("hris-baru")
	if err != nil {
		t.Fatalf("GetAppBySlug after update: %v", err)
	}
	if got.Name != "HRIS Baru" || !got.Public || got.Active || got.APIKey != "upd_new" {
		t.Fatalf("update not persisted: %+v", got)
	}

	mustCreateApp(t, s, "alpha")
	list, err := s.ListApps()
	if err != nil || len(list) != 2 {
		t.Fatalf("ListApps: %v, %v", list, err)
	}
	if list[0].Name > list[1].Name {
		t.Fatalf("ListApps not sorted by name: %+v", list)
	}
}

func mkRelease(appID int64, platform, version string) *Release {
	return &Release{
		AppID: appID, Platform: platform, Version: version, Notes: "n",
		Filename: "app.bin", Size: 10, SHA256: "abc",
	}
}

func TestCreateReleaseSetsLatest(t *testing.T) {
	s := newTestStore(t)
	a := mustCreateApp(t, s, "app")

	r1 := mkRelease(a.ID, "windows", "1.0.0")
	if err := s.CreateRelease(r1); err != nil {
		t.Fatalf("CreateRelease 1.0.0: %v", err)
	}
	r2 := mkRelease(a.ID, "windows", "2.0.0")
	if err := s.CreateRelease(r2); err != nil {
		t.Fatalf("CreateRelease 2.0.0: %v", err)
	}

	latest, err := s.GetLatestRelease(a.ID, "windows")
	if err != nil || latest.Version != "2.0.0" {
		t.Fatalf("latest = %+v, %v; want 2.0.0", latest, err)
	}
	old, err := s.GetRelease(a.ID, "windows", "1.0.0")
	if err != nil || old.IsLatest {
		t.Fatalf("old release should not be latest: %+v, %v", old, err)
	}
	dup := mkRelease(a.ID, "windows", "2.0.0")
	if err := s.CreateRelease(dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate version err = %v, want ErrConflict", err)
	}
	if err := s.CreateRelease(mkRelease(a.ID, "linux", "2.0.0")); err != nil {
		t.Fatalf("same version other platform should be allowed: %v", err)
	}
	if _, err := s.GetLatestRelease(a.ID, "android"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no release err = %v, want ErrNotFound", err)
	}
}

func TestSetLatestRelease(t *testing.T) {
	s := newTestStore(t)
	a := mustCreateApp(t, s, "app")
	other := mustCreateApp(t, s, "other")

	r1 := mkRelease(a.ID, "windows", "1.0.0")
	r2 := mkRelease(a.ID, "windows", "2.0.0")
	if err := s.CreateRelease(r1); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRelease(r2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLatestRelease(a.ID, r1.ID); err != nil {
		t.Fatalf("SetLatestRelease: %v", err)
	}
	latest, err := s.GetLatestRelease(a.ID, "windows")
	if err != nil || latest.Version != "1.0.0" {
		t.Fatalf("latest = %+v, %v; want 1.0.0", latest, err)
	}
	old, _ := s.GetRelease(a.ID, "windows", "2.0.0")
	if old.IsLatest {
		t.Fatal("2.0.0 should no longer be latest")
	}
	if err := s.SetLatestRelease(other.ID, r1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-app SetLatest err = %v, want ErrNotFound", err)
	}
}

func TestDeleteReleasePromotesNext(t *testing.T) {
	s := newTestStore(t)
	a := mustCreateApp(t, s, "app")

	for _, v := range []string{"1.0.0", "1.9.0", "1.10.0"} {
		if err := s.CreateRelease(mkRelease(a.ID, "windows", v)); err != nil {
			t.Fatal(err)
		}
	}
	r10, _ := s.GetRelease(a.ID, "windows", "1.10.0")
	if _, err := s.DeleteRelease(r10.ID); err != nil {
		t.Fatalf("delete 1.10.0: %v", err)
	}
	latest, err := s.GetLatestRelease(a.ID, "windows")
	if err != nil || latest.Version != "1.9.0" {
		t.Fatalf("after delete 1.10.0 latest = %+v, %v; want 1.9.0", latest, err)
	}

	r9, _ := s.GetRelease(a.ID, "windows", "1.9.0")
	if _, err := s.DeleteRelease(r9.ID); err != nil {
		t.Fatalf("delete 1.9.0: %v", err)
	}
	latest, err = s.GetLatestRelease(a.ID, "windows")
	if err != nil || latest.Version != "1.0.0" {
		t.Fatalf("after delete 1.9.0 latest = %+v, %v; want 1.0.0", latest, err)
	}

	r1, _ := s.GetRelease(a.ID, "windows", "1.0.0")
	if _, err := s.DeleteRelease(r1.ID); err != nil {
		t.Fatalf("delete 1.0.0: %v", err)
	}
	if _, err := s.GetLatestRelease(a.ID, "windows"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete all latest err = %v, want ErrNotFound", err)
	}
	if _, err := s.DeleteRelease(99999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
}

func TestHasReleases(t *testing.T) {
	s := newTestStore(t)
	a := mustCreateApp(t, s, "app")
	has, err := s.HasReleases(a.ID)
	if err != nil || has {
		t.Fatalf("HasReleases empty = %v, %v; want false", has, err)
	}
	if err := s.CreateRelease(mkRelease(a.ID, "windows", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	has, err = s.HasReleases(a.ID)
	if err != nil || !has {
		t.Fatalf("HasReleases after insert = %v, %v; want true", has, err)
	}
}
