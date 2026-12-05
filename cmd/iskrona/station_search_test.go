package main

import (
	"slices"
	"strings"
	"testing"
)

func TestRankNPCStations(t *testing.T) {
	index := indexNPCStations([]npcStationMatch{
		{8, "Jiita Housing"},
		{7, "A Jita Moon - Housing"},
		{6, "Z Jita Housing"},
		{5, "Jita Houses"},
		{4, "Jita Housing"},
		{3, "JITA HOUSING"},
		{1, "Jita Hous"},
	})
	for _, tt := range []struct {
		limit int
		want  []int64
	}{
		{10, []int64{1, 5, 3, 4, 6, 7, 8}},
		{3, []int64{1, 5, 3}},
	} {
		var got []int64
		for _, match := range rankNPCStations(index, "jita hous", tt.limit) {
			got = append(got, match.ID)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("limit %d: ranked IDs = %v, want %v", tt.limit, got, tt.want)
		}
	}
}

func TestSearchNPCStations(t *testing.T) {
	expert := npcStationMatch{60003055, expertStationName}
	jita := npcStationMatch{60003760, jita44Name}
	tests := []struct {
		query string
		want  npcStationMatch
	}{
		{"  JITA IV - MOON 11 - EXPERT HOUSING PRODUCTION PLANT  ", expert},
		{"expert housing", expert},
		{"jita hous prod", expert},
		{"jita expret housing", expert},
		{"60003055", expert},
		{"+60003055", expert},
		{"60003760", jita},
		{jita44Name, jita},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			matches := searchNPCStations(tt.query, 10)
			if !slices.Contains(matches, tt.want) {
				t.Fatalf("search = %v, want it to contain %+v", matches, tt.want)
			}
		})
	}
	if got := searchNPCStations("Jita", 2); len(got) != 2 || !strings.HasPrefix(got[0].Name, "Jita") || !strings.HasPrefix(got[1].Name, "Jita") {
		t.Errorf("limited Jita search = %v, want two Jita stations", got)
	}
	if got := searchNPCStations("Jita", 0); len(got) != 0 {
		t.Errorf("zero limit search = %v, want no results", got)
	}
	for _, query := range []string{"", " \t", "6000305", "-60003055", "99999999999999999999", "zzzzzzzz unreachable station"} {
		if got := searchNPCStations(query, 10); len(got) != 0 {
			t.Errorf("search %q = %v, want no results", query, got)
		}
	}
	for _, match := range searchNPCStations("x", 10) {
		if !strings.Contains(strings.ToLower(match.Name), "x") {
			t.Errorf("single-character search produced fuzzy match %+v", match)
		}
	}
}
