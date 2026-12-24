package cli

import (
	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/icons"
)

// loadConfig reads the config leniently: a missing or broken file must never
// stop a command that only needs the glyph style (section 6). The problem is
// reported on stderr and the built-in defaults are used instead.
func (a *App) loadConfig() *config.Config {
	cfg, err := config.Load(a.configPath())
	if err != nil {
		if a.Log != nil {
			a.Log.Warn("config not usable, using defaults", "err", err)
		}
		return config.Defaults()
	}
	return cfg
}

// iconStyle is the one place a command decides how glyphs look: the config's
// icons.tui mode and icons.padding, or nothing at all under --plain.
func (a *App) iconStyle(plain bool) icons.Style {
	return a.loadConfig().IconStyle(plain)
}
