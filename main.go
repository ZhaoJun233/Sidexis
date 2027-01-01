package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/ZhaoJun233/sidexis/internal/win32"
)

//go:embed all:frontend/dist
var assets embed.FS

var appVersion = "0.2.0"

func main() {
	version := flag.Bool("version", false, "打印产品版本并退出")
	mockMode := flag.Bool("mock", false, "启用确定性 Mock 会话回放模式")
	flag.Parse()
	if *version {
		fmt.Println("Sidexis", appVersion)
		os.Exit(0)
	}

	// 支持通过 sidexis://session/<id> 冷启动并自动聚焦目标会话
	initialSessionID, _ := win32.ExtractProtocolSessionIDFromArgs(os.Args[1:])
	app := NewApp(*mockMode, initialSessionID)
	instanceID := "sidexis-desktop-observer-v1"
	if *mockMode {
		instanceID += "-mock"
	}

	err := wails.Run(&options.App{
		Title:             "Sidexis",
		Width:             win32.ExpandedWidthDIP,
		Height:            760,
		MinWidth:          win32.CollapsedWidthDIP,
		MinHeight:         win32.CollapsedHeightDIP,
		Frameless:         true,
		AlwaysOnTop:       true,
		HideWindowOnClose: true,
		BackgroundColour:  &options.RGBA{R: 7, G: 13, B: 25, A: 0},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               instanceID,
			OnSecondInstanceLaunch: app.onSecondInstanceLaunch,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: true,
			WindowIsTranslucent:  true,
			BackdropType:         windows.None,
			Theme:                windows.Dark,
		},
		Bind: []any{
			app,
		},
	})
	if err != nil {
		log.Fatalf("启动 Sidexis 失败: %v", err)
	}
}
