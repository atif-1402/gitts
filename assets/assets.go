// Package assets holds the files gitts embeds in its binary. go:embed cannot
// reach above its own package directory, so the icon lives here rather than
// at the repository root; the path users see at runtime is unchanged (it is
// extracted to the state directory under a content-hashed name).
package assets

import _ "embed"

// IconSVG is the gitts app icon: a green bell with a small orange dot on a
// dark rounded square.
//
//go:embed icon.svg
var IconSVG []byte
