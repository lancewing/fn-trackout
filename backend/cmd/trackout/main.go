package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fn-trackout/internal/trackout"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func envList(name string) []string {
	return filepath.SplitList(os.Getenv(name))
}

func firstExistingDir(paths []string) string {
	for _, path := range paths {
		if path == "" {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
	}
	return ""
}

func resolveBinary(explicit, envName, exeDir, fallback string) string {
	if explicit != "" {
		return explicit
	}
	if fromEnv := os.Getenv(envName); fromEnv != "" {
		return fromEnv
	}
	candidate := filepath.Join(exeDir, fallback)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	if found, err := exec.LookPath(fallback); err == nil {
		return found
	}
	return candidate
}

func buildConfig(flagRoots stringList, ui, ffmpeg, ffprobe string, concurrency int) (trackout.Config, error) {
	roots := append([]string{}, flagRoots...)
	roots = append(roots, envList("TRIM_DATA_ACCESSIBLE_PATHS")...)
	roots = append(roots, envList("TRIM_DATA_SHARE_PATHS")...)

	exe, err := os.Executable()
	if err != nil {
		exe = "trackout"
	}
	exeDir := filepath.Dir(exe)

	if ui == "" {
		ui = os.Getenv("TRACKOUT_UI_DIR")
	}
	if ui == "" {
		ui = firstExistingDir([]string{
			filepath.Join(exeDir, "ui", "public"),
			filepath.Join(exeDir, "ui"),
			filepath.Join("frontend", "dist"),
		})
	}

	ffmpeg = resolveBinary(ffmpeg, "TRACKOUT_FFMPEG", exeDir, "ffmpeg")
	ffprobe = resolveBinary(ffprobe, "TRACKOUT_FFPROBE", exeDir, "ffprobe")

	if concurrency <= 0 {
		if value := os.Getenv("TRACKOUT_CONCURRENCY"); value != "" {
			parsed, err := strconv.Atoi(value)
			if err == nil {
				concurrency = parsed
			}
		}
	}

	pkgVar := os.Getenv("TRIM_PKGVAR")

	concurrencyFile := ""
	if pkgVar != "" {
		concurrencyFile = filepath.Join(pkgVar, "concurrency")
	}
	if concurrency <= 0 {
		concurrency = trackout.LoadConcurrency(concurrencyFile)
	}
	if concurrency <= 0 {
		if runtime.GOARCH == "arm64" {
			concurrency = 1
		} else {
			concurrency = 2
		}
	}
	if concurrency > 8 {
		concurrency = 8
	}
	if concurrency < 1 {
		concurrency = 1
	}

	defaultOutput := os.Getenv("TRACKOUT_DEFAULT_OUTPUT")
	if defaultOutput == "" && pkgVar != "" {
		defaultOutput = trackout.LoadTextSetting(filepath.Join(pkgVar, "default_output"))
	}
	if defaultOutput == "" {
		defaultOutput = firstExistingDir(envList("TRIM_DATA_SHARE_PATHS"))
	}
	if defaultOutput == "" && len(roots) > 0 {
		defaultOutput = firstExistingDir(roots)
	}

	defaultFormat := os.Getenv("TRACKOUT_DEFAULT_FORMAT")
	if defaultFormat == "" && pkgVar != "" {
		defaultFormat = trackout.LoadDefaultFormat(filepath.Join(pkgVar, "default_format"))
	}
	if normalized, err := trackout.NormalizeFormat(defaultFormat); err == nil {
		defaultFormat = normalized
	} else {
		defaultFormat = "mp3"
	}

	localSocket := strings.TrimSpace(os.Getenv("TRACKOUT_LOCAL_SOCKET"))
	localToken := strings.TrimSpace(os.Getenv("TRACKOUT_LOCAL_API_TOKEN"))
	if pkgVar != "" {
		if localSocket == "" {
			localSocket = filepath.Join(pkgVar, "local-api.sock")
		}
		if localToken == "" {
			token, err := trackout.LoadOrCreateLocalToken(filepath.Join(pkgVar, "local_api_token"))
			if err != nil {
				return trackout.Config{}, fmt.Errorf("无法准备本地 API 令牌: %w", err)
			}
			localToken = token
		}
	}
	if localSocket != "" && localToken == "" {
		return trackout.Config{}, fmt.Errorf("本地 API 需要 TRACKOUT_LOCAL_API_TOKEN 或可写的 TRIM_PKGVAR")
	}

	logPath := ""
	historyFile := ""
	presetFile := ""
	if pkgVar != "" {
		_ = os.MkdirAll(pkgVar, 0o755)
		logPath = filepath.Join(pkgVar, "trackout.log")
		historyFile = filepath.Join(pkgVar, "history.json")
		presetFile = filepath.Join(pkgVar, "presets.json")
	}

	prefix := os.Getenv("TRACKOUT_GATEWAY_PREFIX")
	if prefix == "" {
		prefix = "/app/trackout"
	}

	return trackout.Config{
		Roots:           roots,
		DefaultOutput:   defaultOutput,
		DefaultFormat:   defaultFormat,
		FFmpeg:          ffmpeg,
		FFprobe:         ffprobe,
		Concurrency:     concurrency,
		ConcurrencyFile: concurrencyFile,
		GatewayPrefix:   prefix,
		UIDir:           ui,
		LogPath:         logPath,
		TempLogFile:     os.Getenv("TRIM_TEMP_LOGFILE"),
		HistoryFile:     historyFile,
		PresetFile:      presetFile,
		LocalSocket:     localSocket,
		LocalAPIToken:   localToken,
		Trim:            trackout.NewTrimClientFromEnv(),
	}, nil
}

func main() {
	socket := flag.String("socket", "", "unix socket path (fnOS gateway)")
	addr := flag.String("addr", "", "TCP address for local development")
	uiDir := flag.String("ui", "", "directory containing index.html")
	ffmpeg := flag.String("ffmpeg", "", "path to ffmpeg binary")
	ffprobe := flag.String("ffprobe", "", "path to ffprobe binary")
	concurrency := flag.Int("concurrency", 0, "number of parallel conversions")
	var roots stringList
	flag.Var(&roots, "root", "authorized directory (repeatable); defaults to TRIM_DATA_ACCESSIBLE_PATHS")
	flag.Parse()

	cfg, err := buildConfig(roots, *uiDir, *ffmpeg, *ffprobe, *concurrency)
	if err != nil {
		log.Fatal(err)
	}

	logger := log.New(os.Stdout, "[trackout] ", log.LstdFlags)
	if cfg.LogPath != "" {
		file, err := os.OpenFile(cfg.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			log.Printf("无法打开日志文件 %s: %v", cfg.LogPath, err)
		} else {
			defer file.Close()
			logger = log.New(io.MultiWriter(os.Stdout, file), "[trackout] ", log.LstdFlags)
		}
	}

	guard := trackout.NewPathGuard(cfg.Roots)
	hub := trackout.NewHub()
	manager := trackout.NewManager(cfg, guard, hub, logger)
	handler := trackout.NewRootHandler(cfg, manager, guard)

	logger.Printf("starting: roots=%d output=%q format=%q ffmpeg=%q concurrency=%d",
		len(guard.Roots()), cfg.DefaultOutput, cfg.DefaultFormat, cfg.FFmpeg, cfg.Concurrency)

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	var localServer *http.Server
	var localListener net.Listener
	if cfg.LocalSocket != "" {
		_ = os.Remove(cfg.LocalSocket)
		localListener, err = net.Listen("unix", cfg.LocalSocket)
		if err != nil {
			logger.Fatal(fmt.Errorf("本地 API 监听失败: %w", err))
		}
		_ = os.Chmod(cfg.LocalSocket, 0o600)
		localServer = &http.Server{
			Handler:           trackout.NewLocalAPIHandler(cfg, manager, guard, cfg.LocalAPIToken),
			ReadHeaderTimeout: 10 * time.Second,
		}
		logger.Printf("local API listening on unix socket %s", cfg.LocalSocket)
		defer func() {
			_ = localListener.Close()
			_ = os.Remove(cfg.LocalSocket)
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		manager.Shutdown()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		if localServer != nil {
			_ = localServer.Shutdown(shutdownCtx)
		}
	}()

	if localServer != nil {
		go func() {
			if err := localServer.Serve(localListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Printf("本地 API 服务异常: %v", err)
			}
		}()
	}

	var listener net.Listener
	if *socket != "" {
		_ = os.Remove(*socket)
		listener, err = net.Listen("unix", *socket)
		if err == nil {
			logger.Printf("listening on unix socket %s", *socket)
		}
	} else {
		addr := *addr
		if addr == "" {
			addr = "127.0.0.1:8080"
		}
		listener, err = net.Listen("tcp", addr)
		if err == nil {
			logger.Printf("listening on http://%s", addr)
		}
	}
	if err != nil {
		logger.Fatal(fmt.Errorf("监听失败: %w", err))
	}
	defer func() {
		_ = listener.Close()
		if *socket != "" {
			_ = os.Remove(*socket)
		}
	}()

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatal(err)
	}
}
