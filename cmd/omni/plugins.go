package main

// Compiled-in plugins. Remove a line (or add a build tag in the plugin)
// to drop it from the binary; disable at runtime with bot.disable.
import (
	_ "github.com/cstroie/aprs/plugins/callbook"
	_ "github.com/cstroie/aprs/plugins/community"
	_ "github.com/cstroie/aprs/plugins/core"
	_ "github.com/cstroie/aprs/plugins/cwop"
	_ "github.com/cstroie/aprs/plugins/exec"
	_ "github.com/cstroie/aprs/plugins/metar"
	_ "github.com/cstroie/aprs/plugins/osm"
	_ "github.com/cstroie/aprs/plugins/prop"
	_ "github.com/cstroie/aprs/plugins/qcode"
	_ "github.com/cstroie/aprs/plugins/quake"
	_ "github.com/cstroie/aprs/plugins/repeater"
	_ "github.com/cstroie/aprs/plugins/space"
	_ "github.com/cstroie/aprs/plugins/spots"
	_ "github.com/cstroie/aprs/plugins/where"
	_ "github.com/cstroie/aprs/plugins/wx"
)
