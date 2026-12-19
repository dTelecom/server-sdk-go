package main

import (
	"runtime/debug"
	"testing"
)

func TestCheckModule(t *testing.T) {
	valid := &debug.Module{Path: target, Version: "v1.0.22"}
	for _, tc := range []struct {
		name        string
		version     string
		replacement *debug.Module
	}{
		{"missing replacement", "v1.5.4", nil},
		{"higher selected version", "v1.5.5", valid},
		{"different source", "v1.5.4", &debug.Module{Path: "example.com/fork", Version: "v1.0.22"}},
		{"different pin", "v1.5.4", &debug.Module{Path: target, Version: "v1.0.23"}},
		{"local directory", "v1.5.4", &debug.Module{Path: "../protocol"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dep := &debug.Module{Path: source, Version: tc.version, Replace: tc.replacement}
			if checkModule([]*debug.Module{dep}) == nil {
				t.Fatal("accepted incorrect selection")
			}
		})
	}
	if checkModule(nil) == nil {
		t.Fatal("accepted missing dependencies")
	}
	if err := checkModule([]*debug.Module{{Path: source, Version: "v1.5.4", Replace: valid}}); err != nil {
		t.Fatal(err)
	}
}
