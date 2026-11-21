package main

import (
	"embed"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"veepeeen/core"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// Safety net if the exe was built without the requireAdministrator manifest:
	// relaunch elevated (TUN mode needs admin). Pass --no-elevate to skip.
	if runtime.GOOS == "windows" && !core.IsElevated() && !hasArg("--no-elevate") && !hasArg("--elevated") {
		exe, _ := os.Executable()
		if err := core.RelaunchElevated(exe, "--elevated", filepath.Dir(exe)); err == nil {
			return
		}
		// user declined UAC: continue unelevated (Proxy mode still works)
	}

	if hasArg("--relaunch") {
		// started by "Restart as administrator": let the old instance release the single-instance lock
		time.Sleep(2500 * time.Millisecond)
	}
	app := NewApp()
	// open in the last chosen layout (compact switcher by default)
	layout := "compact"
	if st, err := core.NewStore(); err == nil {
		s := core.DefaultSettings()
		s.Ver = 0
		if st.Load("settings.json", &s) {
			s.Migrate()
		}
		s.Normalize()
		layout = s.Layout
	}
	w, h, mw, mh := layoutSize(layout)
	err := wails.Run(&options.App{
		Title:            "VeePeeEn",
		Width:            w,
		Height:           h,
		MinWidth:         mw,
		MinHeight:        mh,
		BackgroundColour: &options.RGBA{R: 11, G: 13, B: 20, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "veepeeen-6f2b1c1e-single-instance",
		},
		Windows: &windows.Options{
			Theme:                windows.Dark,
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}

func hasArg(a string) bool {
	for _, x := range os.Args[1:] {
		if strings.EqualFold(x, a) {
			return true
		}
	}
	return false
}
