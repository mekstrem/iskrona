package main

import (
	"os"
	"testing"
)

func TestResolveStationLive(t *testing.T) {
	if os.Getenv("ISKRONA_EVE_STATION_LIVE") != "1" {
		t.Skip("set ISKRONA_EVE_STATION_LIVE=1 to check public ESI and CCP SDE endpoints")
	}
	c := newEVEClient()
	for _, tc := range []struct {
		name, input string
		want        eveStation
	}{
		{"Jita", "", eveStation{ID: 60003760, Name: jita44Name, OwnerID: 1000035, FactionID: 500001}},
		{"Expert Housing", expertStationName, eveStation{ID: 60003055, Name: expertStationName, OwnerID: 1000027, FactionID: 500001}},
		{"Arnon", "60012607", eveStation{ID: 60012607, Name: arnonStationName, OwnerID: 1000130, FactionID: 500016}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			station, err := c.resolveStation(t.Context(), tc.input)
			if err != nil {
				t.Fatal(err)
			}
			if station != tc.want {
				t.Fatalf("station = %+v, want %+v", station, tc.want)
			}
			t.Logf("resolved %+v", station)
		})
	}
}
