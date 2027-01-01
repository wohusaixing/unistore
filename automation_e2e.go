//go:build e2e

package main

// Importing the MyGo automation plugin makes the GUI listen on MYGO_AUTOMATION
// (for example tcp:127.0.0.1:47899) so external tools can snapshot elements,
// press controls and capture screenshots. Release builds without -tags e2e do
// not include this file.
import _ "github.com/egoist/mygo/plugins/automation"
