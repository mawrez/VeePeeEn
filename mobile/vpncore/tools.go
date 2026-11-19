//go:build tools

package vpncore

// Keeps the gomobile bind runtime in go.mod (gomobile bind needs it in the module).
import _ "github.com/sagernet/gomobile/bind"
