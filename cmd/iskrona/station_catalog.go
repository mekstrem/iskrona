package main

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed data/npc-stations.tsv
var npcStationData string

var npcStationCatalog = func() []npcStationMatch {
	catalog := make([]npcStationMatch, 0, strings.Count(npcStationData, "\n"))
	var lastID int64
	for line := range strings.SplitSeq(strings.TrimSuffix(npcStationData, "\n"), "\n") {
		idText, name, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "\t")
		id, err := strconv.ParseInt(idText, 10, 64)
		if !ok || err != nil || id <= lastID || name == "" {
			panic(fmt.Sprintf("invalid embedded NPC station catalog row: %q", line))
		}
		catalog = append(catalog, npcStationMatch{ID: id, Name: name})
		lastID = id
	}
	return catalog
}()
