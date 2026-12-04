package db

import "testing"

func TestCastInterfaceString(t *testing.T) {
	bTrue := true
	bFalse := false
	var bNil *bool

	if got := CastInterfaceString(&bTrue); got != "'t'" {
		t.Fatalf("expected 't', got %q", got)
	}
	if got := CastInterfaceString(&bFalse); got != "'f'" {
		t.Fatalf("expected 'f', got %q", got)
	}
	if got := CastInterfaceString(bNil); got != "NULL" {
		t.Fatalf("expected NULL, got %q", got)
	}
	if got := CastInterfaceString(true); got != "'t'" {
		t.Fatalf("expected 't', got %q", got)
	}
	if got := CastInterfaceString(false); got != "'f'" {
		t.Fatalf("expected 'f', got %q", got)
	}

	var i64 int64 = 64355040129
	var i64Nil *int64
	if got := CastInterfaceString(i64); got != "64355040129" {
		t.Fatalf("expected '64355040129', got %q", got)
	}
	if got := CastInterfaceString(&i64); got != "64355040129" {
		t.Fatalf("expected '64355040129' for *int64, got %q", got)
	}
	if got := CastInterfaceString(i64Nil); got != "NULL" {
		t.Fatalf("expected NULL for nil *int64, got %q", got)
	}
}

