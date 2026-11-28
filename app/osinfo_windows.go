package main

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// osVersion — «Windows 10.0.14393» (номер сборки различает 1607 LTSB, 22H2, Windows 11).
func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
