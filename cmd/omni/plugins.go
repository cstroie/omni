package main

// Compiled-in plugins. Remove a line (or add a build tag in the plugin)
// to drop it from the binary; disable at runtime with bot.disable.
import (
	_ "github.com/cstroie/omni/plugins/callbook"
	_ "github.com/cstroie/omni/plugins/community"
	_ "github.com/cstroie/omni/plugins/core"
	_ "github.com/cstroie/omni/plugins/cwop"
	_ "github.com/cstroie/omni/plugins/exec"
	_ "github.com/cstroie/omni/plugins/metar"
	_ "github.com/cstroie/omni/plugins/osm"
	_ "github.com/cstroie/omni/plugins/prop"
	_ "github.com/cstroie/omni/plugins/qcode"
	_ "github.com/cstroie/omni/plugins/quake"
	_ "github.com/cstroie/omni/plugins/repeater"
	_ "github.com/cstroie/omni/plugins/space"
	_ "github.com/cstroie/omni/plugins/spots"
	_ "github.com/cstroie/omni/plugins/where"
	_ "github.com/cstroie/omni/plugins/wx"
)
