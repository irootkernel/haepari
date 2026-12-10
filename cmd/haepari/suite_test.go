package main

import (
	"os"
	"testing"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "runner" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	if os.Getenv("HAEPARI_TEST_DAEMON") == "1" {
		os.Exit(run([]string{"daemon", "run"}, os.Stdout, os.Stderr))
	}
	// A CLI child for signal specs: a signal sent to it cannot reach Ginkgo.
	if os.Getenv("HAEPARI_TEST_CLI") == "1" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	// Specs that need AQUARIUM_CONTEXT set it themselves; an inherited value
	// must not change any other spec's output.
	os.Unsetenv("AQUARIUM_CONTEXT")
	os.Exit(m.Run())
}

func TestHaepari(t *testing.T) {
	gomega.RegisterFailHandler(ginkgo.Fail)
	ginkgo.RunSpecs(t, "Haepari Suite")
}
