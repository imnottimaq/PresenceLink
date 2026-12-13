package main

import (
	"lanbridge/internal/catalog"
	"testing"
)

func benchmarkData(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	if err := catalog.ToggleUpdates(dir); err != nil {
		b.Fatal(err)
	}
	data, _ := catalog.Start(dir)
	return data
}
func BenchmarkParseIndex(b *testing.B) {
	data := benchmarkData(b)
	b.ReportAllocs()
	for b.Loop() {
		parseIndex(data)
	}
}
func BenchmarkScan(b *testing.B) {
	db, _ := parseIndex(benchmarkData(b))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := db.scan(); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkForegroundWindow(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		ui("GetForegroundWindow")
	}
}
