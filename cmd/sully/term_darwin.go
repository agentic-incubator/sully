package main

import "syscall"

// ioctlGetTermios is the request that only a terminal answers (see isTerminal).
const ioctlGetTermios = syscall.TIOCGETA
