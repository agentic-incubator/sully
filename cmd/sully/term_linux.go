package main

import "syscall"

// ioctlGetTermios is the request that only a terminal answers (see isTerminal).
//
// UNVERIFIED: this builds for Linux, but it was written on a Mac and has not run on Linux yet.
// TestIsTerminal checks it wherever the tests run.
const ioctlGetTermios = syscall.TCGETS
