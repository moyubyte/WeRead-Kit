package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestSettingRoundTrip(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if _, err := GetSetting(db, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: want ErrNotFound, got %v", err)
	}
	if err := SetSetting(db, "k", "v1"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if err := SetSetting(db, "k", "v2"); err != nil {
		t.Fatalf("SetSetting upsert: %v", err)
	}
	if v, err := GetSetting(db, "k"); err != nil || v != "v2" {
		t.Fatalf("GetSetting = %q, %v; want v2, nil", v, err)
	}
}

// TestDeleteSetting 覆盖删除:删除后读取为 ErrNotFound,重复删除幂等。
func TestDeleteSetting(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if err := SetSetting(db, "weekly_claim_pref:v1", `{"13":2}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if err := DeleteSetting(db, "weekly_claim_pref:v1"); err != nil {
		t.Fatalf("DeleteSetting: %v", err)
	}
	if _, err := GetSetting(db, "weekly_claim_pref:v1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后 want ErrNotFound, got %v", err)
	}
	// 幂等:键不存在时删除不报错。
	if err := DeleteSetting(db, "weekly_claim_pref:v1"); err != nil {
		t.Fatalf("重复删除: %v", err)
	}
}
