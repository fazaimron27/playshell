// Package config parses ~/.config/playshell/config.env into typed settings,
// mirroring playmark's Playmark.Config. Defaults are read at the use site,
// not here; a missing file or invalid value falls back to the default.
package config
