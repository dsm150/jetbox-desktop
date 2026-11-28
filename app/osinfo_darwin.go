package main

import "syscall"

// osVersion — «macOS 15.6».
func osVersion() string {
	v, err := syscall.Sysctl("kern.osproductversion")
	if err != nil || v == "" {
		return "macOS ?"
	}
	return "macOS " + v
}
