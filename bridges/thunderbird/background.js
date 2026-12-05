// sully companion: the background script of the Thunderbird add-on.
//
// This file only starts the bridge. Everything it can do is in core.js, and the rules it follows are
// in rules.js. The Go test in this folder checks that these three lines never grow.
import { createBridge, defaultEnv } from "./core.js";

createBridge(messenger, defaultEnv()).start();
