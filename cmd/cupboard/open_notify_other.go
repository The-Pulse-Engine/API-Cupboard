//go:build !linux && !windows

package main

func notifyOpenFailure(reason string) {}
