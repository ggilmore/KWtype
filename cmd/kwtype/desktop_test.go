package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCapsLockOn(t *testing.T) {
	tests := []struct {
		name       string
		led        string
		brightness string
		want       bool
	}{
		{"lit", "input3::capslock", "1\n", true},
		{"unlit", "input3::capslock", "0\n", false},
		{"ignores other lights", "input3::numlock", "1\n", false},
		{"ignores an unreadable light", "input3::capslock", "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ledDir := t.TempDir()
			if err := os.Mkdir(filepath.Join(ledDir, test.led), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ledDir, test.led, "brightness"), []byte(test.brightness), 0o600); err != nil {
				t.Fatal(err)
			}

			got := capsLockOn(ledDir)

			if got != test.want {
				t.Errorf("capsLockOn() = %v, want %v", got, test.want)
			}
		})
	}

	t.Run("is off without any lights", func(t *testing.T) {
		if capsLockOn(filepath.Join(t.TempDir(), "missing")) {
			t.Error("capsLockOn() = true, want false")
		}
	})
}
