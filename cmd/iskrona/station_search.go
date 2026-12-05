package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type npcStationMatch struct {
	ID   int64
	Name string
}

type indexedNPCStation struct {
	npcStationMatch
	name  string
	words []string
}

var npcStationSearchIndex = sync.OnceValue(func() []indexedNPCStation {
	return indexNPCStations(npcStationCatalog)
})

func indexNPCStations(catalog []npcStationMatch) []indexedNPCStation {
	index := make([]indexedNPCStation, 0, len(catalog))
	for _, station := range catalog {
		name := strings.ToLower(station.Name)
		index = append(index, indexedNPCStation{station, name, stationWords(name)})
	}
	slices.SortFunc(index, func(a, b indexedNPCStation) int {
		return cmp.Or(strings.Compare(a.name, b.name), cmp.Compare(a.ID, b.ID))
	})
	return index
}

func searchNPCStations(query string, limit int) []npcStationMatch {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" || limit <= 0 {
		return nil
	}
	digits := query
	if digits[0] == '+' || digits[0] == '-' {
		digits = digits[1:]
	}
	if digits != "" && strings.Trim(digits, "0123456789") == "" {
		id, err := strconv.ParseInt(query, 10, 64)
		if err == nil {
			for _, station := range npcStationCatalog {
				if station.ID == id {
					return []npcStationMatch{station}
				}
			}
		}
		return nil
	}
	return rankNPCStations(npcStationSearchIndex(), query, limit)
}

func stationWords(name string) []string {
	return strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func rankNPCStations(index []indexedNPCStation, query string, limit int) []npcStationMatch {
	words := stationWords(query)
	if len(words) == 0 {
		return nil
	}
	const (
		exact = iota
		prefix
		substring
		token
		fuzzy
	)
	var buckets [fuzzy + 1][]npcStationMatch
	for _, station := range index {
		var rank int
		switch {
		case station.name == query:
			rank = exact
		case strings.HasPrefix(station.name, query):
			rank = prefix
		case strings.Contains(station.name, query):
			rank = substring
		case len(words) > 1 && stationWordsMatch(station.words, words, false):
			rank = token
		case stationWordsMatch(station.words, words, true):
			rank = fuzzy
		default:
			continue
		}
		if len(buckets[rank]) < limit {
			buckets[rank] = append(buckets[rank], station.npcStationMatch)
		}
	}
	var matches []npcStationMatch
	for _, bucket := range buckets {
		matches = append(matches, bucket[:min(len(bucket), limit-len(matches))]...)
		if len(matches) == limit {
			break
		}
	}
	return matches
}

func stationWordsMatch(name, query []string, fuzzy bool) bool {
	for _, word := range query {
		allowTypo := fuzzy && utf8.RuneCountInString(word) >= 4
		for len(name) > 0 && !strings.HasPrefix(name[0], word) &&
			!(allowTypo && stationWordTypo(word, name[0])) {
			name = name[1:]
		}
		if len(name) == 0 {
			return false
		}
		name = name[1:]
	}
	return true
}

// stationWordTypo accepts one insertion, deletion, substitution, or adjacent swap.
func stationWordTypo(query, word string) bool {
	for query != "" && word != "" {
		q, qSize := utf8.DecodeRuneInString(query)
		w, wSize := utf8.DecodeRuneInString(word)
		qRest, wRest := query[qSize:], word[wSize:]
		if q != w {
			if qRest == wRest || qRest == word || query == wRest {
				return true
			}
			qNext, qNextSize := utf8.DecodeRuneInString(qRest)
			wNext, wNextSize := utf8.DecodeRuneInString(wRest)
			return q == wNext && w == qNext && qRest[qNextSize:] == wRest[wNextSize:]
		}
		query, word = qRest, wRest
	}
	return utf8.RuneCountInString(query)+utf8.RuneCountInString(word) == 1
}
