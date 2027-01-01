package tui

import (
	"testing"
)

func BenchmarkHeaderFooterInputOnly(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	m := benchModel()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = header(m)
		_ = footer(m)
		_ = inputRow(m)
	}
}

func BenchmarkBodyOnly(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	m := benchModel()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = body(m, 30)
	}
}
