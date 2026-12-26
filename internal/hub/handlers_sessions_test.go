package hub

import (
	"testing"

	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func TestPaginateSessionHits(t *testing.T) {
	all := make([]telemetry.SearchHit, 5)
	for i := range all {
		all[i] = telemetry.SearchHit{CascadeID: string(rune('a' + i))}
	}

	hits, more := paginateSessionHits(all, 0, 2)
	if len(hits) != 2 || !more || hits[0].CascadeID != "a" || hits[1].CascadeID != "b" {
		t.Fatalf("first page = %+v more=%v", hits, more)
	}

	hits, more = paginateSessionHits(all, 2, 2)
	if len(hits) != 2 || !more || hits[0].CascadeID != "c" {
		t.Fatalf("second page = %+v more=%v", hits, more)
	}

	hits, more = paginateSessionHits(all, 4, 2)
	if len(hits) != 1 || more || hits[0].CascadeID != "e" {
		t.Fatalf("last page = %+v more=%v", hits, more)
	}

	hits, more = paginateSessionHits(all, 9, 2)
	if len(hits) != 0 || more {
		t.Fatalf("out of range = %+v more=%v", hits, more)
	}

	hits, more = paginateSessionHits(all, -3, 0)
	if len(hits) != 5 || more {
		t.Fatalf("defaults = %+v more=%v", hits, more)
	}
}
