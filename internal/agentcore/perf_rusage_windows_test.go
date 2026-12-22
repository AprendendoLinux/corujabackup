//go:build windows

package agentcore

type syscallRusage struct{ user, sys float64 }

func getrusage(*syscallRusage) {}
