// main.go - Entry point for CLI client
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Nomadcxx/sysc-walls/internal/config"
)

func main() {
	// Simple commands without complex flag parsing
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := os.Args[1]

	switch cmd {
	case "set":
		handleSetCommand(os.Args[2:])
	case "run":
		handleRunCommand(os.Args[2:])
	case "test":
		handleTestCommand(os.Args[2:])
	case "start":
		handleStartCommand()
	case "stop":
		handleStopCommand()
	case "status":
		handleStatusCommand()
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf("Usage: sysc-walls [command] [args...]\n\n")
	fmt.Println("Commands:")
	fmt.Println("  set <key> <value>  Set one or more configuration values")
	fmt.Println("  run [effect] [theme] Run screensaver display (foreground)")
	fmt.Println("  test [effect] [theme] Test screensaver (10s preview)")
	fmt.Println("  start              Start the daemon service")
	fmt.Println("  stop               Stop the daemon service")
	fmt.Println("  status             Check daemon and service status")
	fmt.Println("  help               Show this help message")

	fmt.Println("\nSet commands:")
	fmt.Println("  sysc-walls set effect matrix")
	fmt.Println("  sysc-walls set theme dracula")
	fmt.Println("  sysc-walls set follow-shell true|false")
	fmt.Println("  sysc-walls set timeout 5m")
	fmt.Println("  sysc-walls set file ~/.config/sysc-walls/art.txt")
	fmt.Println("  sysc-walls set datetime true datetime-position top")
	fmt.Println("  sysc-walls set kitty")
	fmt.Println("  sysc-walls set fullscreen")

	fmt.Println("\nRun commands:")
	fmt.Println("  sysc-walls run matrix dracula")
	fmt.Println("  sysc-walls run fire nord")
	fmt.Println("  sysc-walls run  # uses current config")
}

// handleSetCommand applies every key and value in pairs, or none of them: the
// file is written once, after the last value has been accepted. The keys that
// take no value may stand alone.
func handleSetCommand(pairs []string) {
	if len(pairs) == 1 && settingTakesNoValue(pairs[0]) {
		pairs = append(pairs, "")
	}
	if len(pairs) == 0 || len(pairs)%2 != 0 {
		fmt.Fprintf(os.Stderr, "Usage: sysc-walls set <key> <value> [<key> <value>...]\n")
		os.Exit(1)
	}

	// Defaults must not stand in for a file that could not be read: saving
	// them would replace the user's settings.
	cfg := config.NewConfig()
	if err := cfg.LoadFromFile(defaultConfigPath()); err != nil {
		fmt.Fprintf(os.Stderr, "Error reading config: %v\n", err)
		os.Exit(1)
	}

	// The confirmations are only printed once the change is on disk, so a
	// failed write can never be reported as a success.
	var confirm []string
	seen := make(map[string]bool)
	for i := 0; i < len(pairs); i += 2 {
		key := pairs[i]
		if seen[key] {
			fmt.Fprintf(os.Stderr, "Config key given twice: %s\n", key)
			os.Exit(1)
		}
		seen[key] = true
		line, err := applySetting(cfg, key, pairs[i+1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		confirm = append(confirm, line)
	}

	// A failed save is a failure. Reporting it as a warning and exiting 0
	// would tell the user their change took effect when the file on disk
	// still holds the old value.
	if err := cfg.SaveToFile(defaultConfigPath()); err != nil {
		fmt.Fprintf(os.Stderr, "Error saving config: %v\n", err)
		os.Exit(1)
	}

	for _, line := range confirm {
		fmt.Println(line)
	}
}

func settingTakesNoValue(key string) bool {
	switch key {
	case "kitty", "xterm", "fullscreen", "windowed":
		return true
	}
	return false
}

// applySetting changes one setting in cfg and returns the line that confirms it.
func applySetting(cfg *config.Config, key, value string) (string, error) {
	switch key {
	case "effect":
		if err := cfg.SetAnimationEffect(value); err != nil {
			return "", fmt.Errorf("Error setting effect: %w", err)
		}
		return fmt.Sprintf("Set animation effect to: %s", value), nil
	case "theme":
		if err := cfg.SetAnimationTheme(value); err != nil {
			return "", fmt.Errorf("Error setting theme: %w", err)
		}
		return fmt.Sprintf("Set animation theme to: %s", value), nil
	case "follow-shell":
		follow, err := strconv.ParseBool(value)
		if err != nil {
			return "", fmt.Errorf("Error setting shell theme following: invalid boolean %q", value)
		}
		cfg.SetFollowShellTheme(follow)
		return fmt.Sprintf("Follow sysc-shell theme: %t", follow), nil
	case "timeout":
		if err := cfg.SetIdleTimeout(value); err != nil {
			return "", fmt.Errorf("Error setting timeout: %w", err)
		}
		return fmt.Sprintf("Set idle timeout to: %s", value), nil
	case "file":
		if err := cfg.SetAnimationFile(value); err != nil {
			return "", fmt.Errorf("Error setting artwork: %w", err)
		}
		if value == "" {
			return "Using built-in artwork", nil
		}
		return fmt.Sprintf("Set artwork to: %s", cfg.GetAnimationFile()), nil
	case "datetime":
		show, err := strconv.ParseBool(value)
		if err != nil {
			return "", fmt.Errorf("Error setting date and time: invalid boolean %q", value)
		}
		cfg.SetAnimationDatetime(show)
		return fmt.Sprintf("Show date and time: %t", show), nil
	case "datetime-position":
		if err := cfg.SetDatetimePosition(value); err != nil {
			return "", fmt.Errorf("Error setting date and time position: %w", err)
		}
		return fmt.Sprintf("Set date and time position to: %s", cfg.GetDatetimePosition()), nil
	case "kitty":
		cfg.SetTerminalKitty(true)
		return "Terminal set to: kitty", nil
	case "xterm":
		cfg.SetTerminalKitty(false)
		return "Terminal set to: xterm", nil
	case "fullscreen":
		cfg.SetTerminalFullscreen(true)
		return "Display mode set to: fullscreen", nil
	case "windowed":
		cfg.SetTerminalFullscreen(false)
		return "Display mode set to: windowed", nil
	}
	return "", fmt.Errorf("Unknown config key: %s", key)
}

func handleRunCommand(args []string) {
	cfg := loadConfig()

	// Get display binary
	displayBinary, err := config.FindDisplayBinary()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// Build command args
	cmdArgs := buildDisplayArgs(cfg, args)

	// Run in foreground
	fmt.Printf("Running screensaver (Ctrl+C to stop)\n")
	runDisplayForeground(displayBinary, cmdArgs, 0)
}

func handleTestCommand(args []string) {
	cfg := loadConfig()

	// Get display binary
	displayBinary, err := config.FindDisplayBinary()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// Build command args
	cmdArgs := buildDisplayArgs(cfg, args)

	// Run with 10 second timeout
	fmt.Printf("Test mode: 10 second preview (Ctrl+C to stop early)\n")
	runDisplayForeground(displayBinary, cmdArgs, 10*time.Second)
}

func handleStartCommand() {
	fmt.Println("Starting sysc-walls daemon...")
	cmd := exec.Command("systemctl", "--user", "start", "sysc-walls.service")
	output, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start daemon: %v\n%s\n", err, output)
		os.Exit(1)
	}
	fmt.Println("Daemon started successfully")
}

func handleStopCommand() {
	fmt.Println("Stopping sysc-walls daemon...")
	cmd := exec.Command("systemctl", "--user", "stop", "sysc-walls.service")
	output, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to stop daemon: %v\n%s\n", err, output)
		os.Exit(1)
	}
	fmt.Println("Daemon stopped successfully")
}

func handleStatusCommand() {
	cfg := loadConfig()

	fmt.Println("Configuration:")
	fmt.Printf("  Effect: %s\n", cfg.GetAnimationEffect())
	fmt.Printf("  Theme: %s\n", cfg.GetAnimationTheme())
	fmt.Printf("  Idle timeout: %v\n", cfg.GetIdleTimeout())
	if cfg.IsTerminalKitty() {
		fmt.Println("  Terminal: kitty")
	} else {
		fmt.Println("  Terminal: xterm")
	}
	if cfg.IsTerminalFullscreen() {
		fmt.Println("  Display: fullscreen")
	} else {
		fmt.Println("  Display: windowed")
	}

	fmt.Println("\nService status:")
	cmd := exec.Command("systemctl", "--user", "status", "sysc-walls.service")
	output, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Failed to get service status: %v\n", err)
	}
	fmt.Print(string(output))
}

// loadConfig loads the configuration from the default path
func loadConfig() *config.Config {
	cfg := config.NewConfig()
	configPath := defaultConfigPath()
	if err := cfg.LoadFromFile(configPath); err != nil {
		// Use defaults if config doesn't exist
		fmt.Fprintf(os.Stderr, "Warning: Could not load config from %s: %v\n", configPath, err)
		fmt.Fprintf(os.Stderr, "Using default configuration\n")
	}
	return cfg
}

// defaultConfigPath returns the config path the client reads and writes, the
// same path the daemon loads.
func defaultConfigPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Failed to get home directory: %v\n", err)
		os.Exit(1)
	}
	return filepath.Join(homeDir, ".config", "sysc-walls", "daemon.conf")
}

// buildDisplayArgs builds the argument list for sysc-walls-display
func buildDisplayArgs(cfg *config.Config, overrides []string) []string {
	effect := cfg.GetAnimationEffect()
	theme := cfg.GetAnimationTheme()

	// Override with command line args
	if len(overrides) >= 1 {
		effect = overrides[0]
	}
	if len(overrides) >= 2 {
		theme = overrides[1]
	}

	args := []string{
		"--effect", effect,
		"--theme", theme,
	}

	// Add file if configured
	if file := cfg.GetAnimationFile(); file != "" {
		args = append(args, "--file", file)
	}

	// Add datetime if enabled
	if cfg.GetAnimationDatetime() {
		args = append(args, "--datetime")
		args = append(args, "--datetime-position", cfg.GetDatetimePosition())
	}

	// Add fullscreen
	args = append(args, "--fullscreen")

	return args
}

// displayTerminateGrace bounds how long the display process gets to restore
// the terminal after SIGTERM. A process that ignores the signal is killed, but
// the graceful signal is always sent first so the deferred restore can run.
var displayTerminateGrace = 2 * time.Second

// runDisplayForeground runs the display binary in foreground with optional timeout.
//
// The child owns the terminal restore sequence, so it is stopped with SIGTERM
// and given a bounded grace period instead of being killed by context
// cancellation. A hard kill would leave the cursor hidden.
func runDisplayForeground(binary string, args []string, timeout time.Duration) {
	cmd := exec.Command(binary, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error running display: %v\n", err)
		os.Exit(1)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	// Handle Ctrl+C gracefully
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	var timeoutC <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		timeoutC = timer.C
	}

	message := ""
	select {
	case err := <-done:
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error running display: %v\n", err)
			os.Exit(1)
		}
		return
	case <-timeoutC:
		message = "\nPreview completed"
	case <-sigChan:
		message = "\nStopped by user"
	}

	stopDisplay(cmd.Process, done)
	fmt.Println(message)
}

// stopDisplay asks the display process to shut down cleanly, then kills it if
// it does not exit within displayTerminateGrace.
func stopDisplay(process *os.Process, done <-chan error) {
	if process == nil {
		return
	}
	_ = process.Signal(syscall.SIGTERM)

	timer := time.NewTimer(displayTerminateGrace)
	defer timer.Stop()
	select {
	case <-done:
		return
	case <-timer.C:
	}

	_ = process.Kill()
	<-done
}
