// config.go - Configuration management
package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	syscGo "github.com/Nomadcxx/sysc-Go/animations"
	wallAnimations "github.com/Nomadcxx/sysc-walls/internal/animations"
	"github.com/Nomadcxx/sysc-walls/internal/version"
)

// Available animation effects - auto-generated from sysc-Go registry
var AvailableEffects = wallAnimations.AvailableEffectNames()

// Available color themes - auto-generated from sysc-Go registry
var AvailableThemes = syscGo.GetThemeNames()

// MinimumSyscGoVersion is the minimum required version of sysc-Go.
//
// It aliases version.MinSyscGoVersion so the advertised requirement and the
// enforced one cannot drift apart again.
const MinimumSyscGoVersion = version.MinSyscGoVersion

// FindDisplayBinary locates sysc-walls-display beside the current binary,
// under the user's local bin directory, or in the usual executable paths.
func FindDisplayBinary() (string, error) {
	executablePath, _ := os.Executable()
	homeDir, _ := os.UserHomeDir()
	return findDisplayBinary(executablePath, homeDir)
}

// systemDisplayLocations are the last places findDisplayBinary looks. Only
// absolute paths: the daemon runs the lookup at every idle event and the user
// unit starts in the home directory, so a relative entry would run whatever
// file named sysc-walls-display landed there (audit sysc-2366). Development
// builds sit beside the daemon and are found by the first lookup.
var systemDisplayLocations = []string{
	"/usr/bin/sysc-walls-display",
	"/usr/local/bin/sysc-walls-display",
}

func findDisplayBinary(executablePath, homeDir string) (string, error) {
	if executablePath != "" {
		if resolved, err := filepath.EvalSymlinks(executablePath); err == nil {
			resolved = filepath.Clean(resolved)
			if resolved != "/proc" && !strings.HasPrefix(resolved, "/proc/") {
				if path, err := exec.LookPath(filepath.Join(filepath.Dir(resolved), "sysc-walls-display")); err == nil {
					return path, nil
				}
			}
		}
	}

	if homeDir != "" {
		if path, err := exec.LookPath(filepath.Join(homeDir, ".local", "bin", "sysc-walls-display")); err == nil {
			return path, nil
		}
	}

	if path, err := exec.LookPath("sysc-walls-display"); err == nil {
		return path, nil
	}

	for _, loc := range systemDisplayLocations {
		if path, err := exec.LookPath(loc); err == nil {
			return path, nil
		}
	}

	return "", fmt.Errorf("sysc-walls-display binary not found beside executable, under ~/.local/bin, in PATH, or in standard locations")
}

// Config represents the daemon configuration
type Config struct {
	idleTimeout        time.Duration
	respectInhibitors  bool
	minDuration        time.Duration
	debug              bool
	animationEffect    string
	animationTheme     string
	followShellTheme   bool
	animationFile      string // Custom artwork file path for text-based effects
	animationDatetime  bool   // Show date/time display in screensaver
	datetimePosition   string // Position of datetime: "top", "center", "bottom"
	datetimeInterval   time.Duration
	cycleAnimations    bool
	cycleInterval      time.Duration // How often to switch animations when cycling
	terminalKitty      bool
	terminalFullscreen bool
}

// NewConfig creates a new configuration instance
func NewConfig() *Config {
	return &Config{
		idleTimeout:        300 * time.Second, // 5 minutes default
		respectInhibitors:  true,
		minDuration:        30 * time.Second, // 30 seconds default
		debug:              false,
		animationEffect:    "matrix-art",
		animationTheme:     "rama",
		followShellTheme:   true,
		animationDatetime:  false,
		datetimePosition:   "bottom", // datetime position: top, center, or bottom
		datetimeInterval:   1 * time.Second,
		cycleAnimations:    false,
		cycleInterval:      5 * time.Minute, // 5 minutes default for animation cycling
		terminalKitty:      true,
		terminalFullscreen: true,
	}
}

// resolveConfigPath expands environment variables and a leading "~" in a
// config path. os.ExpandEnv alone leaves "~" untouched, which would make a
// path like "~/.config/sysc-walls/daemon.conf" relative to the current
// working directory instead of the user's home.
func resolveConfigPath(configPath string) string {
	expandedPath := os.ExpandEnv(configPath)

	if expandedPath == "~" || strings.HasPrefix(expandedPath, "~/") {
		homeDir, err := os.UserHomeDir()
		if err == nil && homeDir != "" {
			if expandedPath == "~" {
				return homeDir
			}
			return filepath.Join(homeDir, expandedPath[2:])
		}
	}

	return expandedPath
}

// LoadFromFile loads configuration from a file
func (c *Config) LoadFromFile(configPath string) error {
	// Expand environment variables and home directory if needed
	expandedPath := resolveConfigPath(configPath)

	// Create directory if it doesn't exist
	dir := filepath.Dir(expandedPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Try to read the config file
	file, err := os.Open(expandedPath)
	if err != nil {
		// Config file doesn't exist, create a default one
		return c.createDefaultConfig(expandedPath)
	}
	defer file.Close()

	// Parse the config file
	// Simple INI-style format
	scanner := bufio.NewScanner(file)
	currentSection := ""

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Skip comments and empty lines
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Check for section header [section]
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			currentSection = strings.Trim(line, "[]")
			continue
		}

		// Split by '=' to get key-value pairs
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		// Prepend section to key if we're in a section
		if currentSection != "" {
			key = currentSection + "." + key
		}

		c.parseConfigLine(key, value)
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("error reading config file: %w", err)
	}

	return nil
}

// parseConfigLine parses a single configuration line
func (c *Config) parseConfigLine(key, value string) {
	switch key {
	case "idle.timeout":
		if duration, err := parseDuration(value); err == nil {
			if duration > 0 {
				c.idleTimeout = duration
			} else {
				fmt.Fprintf(os.Stderr, "Warning: Invalid idle timeout '%s'. Must be > 0. Using default.\n", value)
			}
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid idle timeout '%s': %v. Using default.\n", value, err)
		}
	case "idle.respect_inhibitors":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.respectInhibitors = boolVal
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid idle respect_inhibitors value '%s': %v. Keeping current setting.\n", value, err)
		}
	case "idle.min_duration":
		if duration, err := parseDuration(value); err == nil {
			c.minDuration = duration
		}
	case "daemon.debug":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.debug = boolVal
		}
	case "animation.effect":
		if IsValidEffect(value) {
			c.animationEffect = value
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid animation effect '%s' in config file. Using default.\n", value)
			fmt.Fprintf(os.Stderr, "Available effects: %s\n", strings.Join(AvailableEffects, ", "))
		}
	case "animation.theme":
		if IsValidTheme(value) {
			c.animationTheme = value
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid animation theme '%s' in config file. Using default.\n", value)
			fmt.Fprintf(os.Stderr, "Available themes: %s\n", strings.Join(AvailableThemes, ", "))
		}
	case "animation.follow_shell":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.followShellTheme = boolVal
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid follow_shell value '%s'. Using current setting.\n", value)
		}
	case "animation.file":
		// Expand environment variables and home directory
		expandedPath := os.ExpandEnv(value)
		// Only expand ~ if HOME is set and valid
		if strings.HasPrefix(expandedPath, "~") {
			homeDir := os.Getenv("HOME")
			if homeDir != "" && filepath.IsAbs(homeDir) {
				expandedPath = strings.Replace(expandedPath, "~", homeDir, 1)
			} else {
				fmt.Fprintf(os.Stderr, "Warning: Cannot expand '~' - HOME not set or invalid. Ignoring '%s'.\n", value)
				break
			}
		}
		// Validate that file path is absolute
		if filepath.IsAbs(expandedPath) {
			c.animationFile = expandedPath
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Animation file path must be absolute, got '%s'. Ignoring.\n", value)
		}
	case "animation.datetime":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.animationDatetime = boolVal
		}
	case "datetime.position":
		// Validate position value
		value = strings.ToLower(value)
		if value == "top" || value == "center" || value == "centre" || value == "bottom" {
			// Normalize "centre" to "center"
			if value == "centre" {
				value = "center"
			}
			c.datetimePosition = value
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid datetime position '%s'. Must be top, center, or bottom. Using default.\n", value)
		}
	case "datetime.interval":
		if duration, err := parseDuration(value); err == nil {
			if duration > 0 {
				c.datetimeInterval = duration
			} else {
				fmt.Fprintf(os.Stderr, "Warning: Invalid datetime interval '%s'. Must be > 0. Using default.\n", value)
			}
		} else {
			fmt.Fprintf(os.Stderr, "Warning: Invalid datetime interval '%s': %v. Using default.\n", value, err)
		}
	case "animation.cycle":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.cycleAnimations = boolVal
		}
	case "animation.cycle_interval":
		if duration, err := parseDuration(value); err == nil {
			if duration > 0 {
				c.cycleInterval = duration
			}
		}
	case "terminal.kitty":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.terminalKitty = boolVal
		}
	case "terminal.fullscreen":
		if boolVal, err := strconv.ParseBool(value); err == nil {
			c.terminalFullscreen = boolVal
		}
	}
}

// parseDuration parses a duration string (supports seconds, minutes, etc.)
// Maximum duration is 24 hours to prevent overflow
func parseDuration(value string) (time.Duration, error) {
	const maxSeconds = 86400 // 24 hours max
	const maxMinutes = 1440  // 24 hours max
	const maxHours = 24      // 24 hours max

	// Simple parser for common duration formats
	if strings.HasSuffix(value, "s") {
		if seconds, err := strconv.Atoi(strings.TrimSuffix(value, "s")); err == nil {
			if seconds < 0 {
				return 0, fmt.Errorf("duration cannot be negative: %s", value)
			}
			if seconds > maxSeconds {
				return 0, fmt.Errorf("duration too large (max %ds): %s", maxSeconds, value)
			}
			return time.Duration(seconds) * time.Second, nil
		}
	} else if strings.HasSuffix(value, "m") {
		if minutes, err := strconv.Atoi(strings.TrimSuffix(value, "m")); err == nil {
			if minutes < 0 {
				return 0, fmt.Errorf("duration cannot be negative: %s", value)
			}
			if minutes > maxMinutes {
				return 0, fmt.Errorf("duration too large (max %dm): %s", maxMinutes, value)
			}
			return time.Duration(minutes) * time.Minute, nil
		}
	} else if strings.HasSuffix(value, "h") {
		if hours, err := strconv.Atoi(strings.TrimSuffix(value, "h")); err == nil {
			if hours < 0 {
				return 0, fmt.Errorf("duration cannot be negative: %s", value)
			}
			if hours > maxHours {
				return 0, fmt.Errorf("duration too large (max %dh): %s", maxHours, value)
			}
			return time.Duration(hours) * time.Hour, nil
		}
	}

	// Try parsing as a number of seconds
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds < 0 {
			return 0, fmt.Errorf("duration cannot be negative: %s", value)
		}
		if seconds > maxSeconds {
			return 0, fmt.Errorf("duration too large (max %ds): %s", maxSeconds, value)
		}
		return time.Duration(seconds) * time.Second, nil
	}

	return 0, fmt.Errorf("invalid duration format: %s", value)
}

// CheckSyscGoVersion verifies that the sysc-Go library version is compatible
func CheckSyscGoVersion() error {
	actualVersion := syscGo.GetLibraryVersion()
	if actualVersion < MinimumSyscGoVersion {
		return fmt.Errorf("sysc-Go version mismatch: found %s, requires >= %s",
			actualVersion, MinimumSyscGoVersion)
	}
	return nil
}

// GetSyscGoVersion returns the current sysc-Go library version
func GetSyscGoVersion() string {
	return syscGo.GetLibraryVersion()
}

// createDefaultConfig creates a default configuration file
func (c *Config) createDefaultConfig(configPath string) error {
	// Create default config file
	file, err := os.Create(configPath)
	if err != nil {
		return fmt.Errorf("failed to create config file: %w", err)
	}
	defer file.Close()

	// Write default config
	lines := []string{
		"# sysc-walls daemon configuration",
		"",
		"[idle]",
		fmt.Sprintf("timeout = %s", formatDuration(c.idleTimeout)),
		fmt.Sprintf("min_duration = %s", formatDuration(c.minDuration)),
		fmt.Sprintf("respect_inhibitors = %t", c.respectInhibitors),
		"",
		"[daemon]",
		fmt.Sprintf("debug = %t", c.debug),
		"",
		"[animation]",
		fmt.Sprintf("effect = %s", c.animationEffect),
		"# Available effects: " + strings.Join(AvailableEffects, ", "),
		fmt.Sprintf("theme = %s", c.animationTheme),
		"# Available themes: " + strings.Join(AvailableThemes, ", "),
		fmt.Sprintf("follow_shell = %t", c.followShellTheme),
		"# Follow sysc-shell's named theme; set false to use the theme above",
		fmt.Sprintf("datetime = %t", c.animationDatetime),
		fmt.Sprintf("cycle = %t", c.cycleAnimations),
		fmt.Sprintf("cycle_interval = %s", formatDuration(c.cycleInterval)),
		"",
		"[datetime]",
		fmt.Sprintf("position = %s", c.datetimePosition),
		fmt.Sprintf("interval = %s", formatDuration(c.datetimeInterval)),
		"",
		"[terminal]",
		fmt.Sprintf("kitty = %t", c.terminalKitty),
		fmt.Sprintf("fullscreen = %t", c.terminalFullscreen),
	}

	for _, line := range lines {
		if _, err := file.WriteString(line + "\n"); err != nil {
			return fmt.Errorf("failed to write to config file: %w", err)
		}
	}

	return nil
}

// formatDuration formats a duration as a string
func formatDuration(d time.Duration) string {
	if d >= time.Hour && d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return fmt.Sprintf("%ds", d/time.Second)
}

// SaveToFile saves the configuration to a file
func (c *Config) SaveToFile(configPath string) error {
	// Expand environment variables and home directory if needed
	expandedPath := resolveConfigPath(configPath)

	// Use default path if not provided
	if expandedPath == "" {
		expandedPath = resolveConfigPath("~/.config/sysc-walls/daemon.conf")
	}

	// Create directory if it doesn't exist
	dir := filepath.Dir(expandedPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Write config
	lines := []string{
		"# sysc-walls daemon configuration",
		"",
		"[idle]",
		fmt.Sprintf("timeout = %s", formatDuration(c.idleTimeout)),
		fmt.Sprintf("min_duration = %s", formatDuration(c.minDuration)),
		fmt.Sprintf("respect_inhibitors = %t", c.respectInhibitors),
		"",
		"[daemon]",
		fmt.Sprintf("debug = %t", c.debug),
		"",
		"[animation]",
		fmt.Sprintf("effect = %s", c.animationEffect),
		"# Available effects: " + strings.Join(AvailableEffects, ", "),
		fmt.Sprintf("theme = %s", c.animationTheme),
		"# Available themes: " + strings.Join(AvailableThemes, ", "),
		fmt.Sprintf("follow_shell = %t", c.followShellTheme),
		"# Follow sysc-shell's named theme; set false to use the theme above",
		fmt.Sprintf("datetime = %t", c.animationDatetime),
		fmt.Sprintf("cycle = %t", c.cycleAnimations),
		fmt.Sprintf("cycle_interval = %s", formatDuration(c.cycleInterval)),
	}
	if c.animationFile != "" {
		lines = append(lines, fmt.Sprintf("file = %s", c.animationFile))
	}
	lines = append(lines,
		"",
		"[datetime]",
		fmt.Sprintf("position = %s", c.datetimePosition),
		fmt.Sprintf("interval = %s", formatDuration(c.datetimeInterval)),
		"",
		"[terminal]",
		fmt.Sprintf("kitty = %t", c.terminalKitty),
		fmt.Sprintf("fullscreen = %t", c.terminalFullscreen),
	)

	return writeConfigAtomically(expandedPath, []byte(strings.Join(lines, "\n")+"\n"))
}

func writeConfigAtomically(path string, contents []byte) error {
	var err error
	path, err = resolveConfigWritePath(path)
	if err != nil {
		return fmt.Errorf("failed to resolve config file: %w", err)
	}

	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to inspect config file: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".sysc-walls-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temporary config file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(contents); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to write temporary config file: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to set config file mode: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to sync temporary config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temporary config file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("failed to replace config file: %w", err)
	}
	return nil
}

func resolveConfigWritePath(path string) (string, error) {
	for i := 0; i < 255; i++ {
		info, err := os.Lstat(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return "", err
			}
			dir, err := filepath.EvalSymlinks(filepath.Dir(path))
			if err != nil {
				return "", err
			}
			return filepath.Join(dir, filepath.Base(path)), nil
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return filepath.EvalSymlinks(path)
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = filepath.Clean(target)
	}
	return "", fmt.Errorf("too many symlinks")
}

// GetIdleTimeout returns the idle timeout duration
func (c *Config) GetIdleTimeout() time.Duration {
	return c.idleTimeout
}

// GetRespectInhibitors reports whether compositor idle inhibitors delay the screensaver.
func (c *Config) GetRespectInhibitors() bool {
	return c.respectInhibitors
}

// SetIdleTimeout sets the idle timeout duration. A non-positive timeout is
// refused: it would arm the daemon's fallback timer with no delay, launching
// the screensaver and re-arming as fast as the CPU allows.
func (c *Config) SetIdleTimeout(timeoutStr string) error {
	duration, err := parseDuration(timeoutStr)
	if err != nil {
		return err
	}
	if duration <= 0 {
		return fmt.Errorf("idle timeout must be greater than zero: %s", timeoutStr)
	}
	c.idleTimeout = duration
	return nil
}

// GetMinDuration returns the minimum duration the screensaver should run
func (c *Config) GetMinDuration() time.Duration {
	return c.minDuration
}

// IsDebug returns whether debug mode is enabled
func (c *Config) IsDebug() bool {
	return c.debug
}

// SetDebug sets debug mode
func (c *Config) SetDebug(debug bool) {
	c.debug = debug
}

// GetAnimationEffect returns the default animation effect
func (c *Config) GetAnimationEffect() string {
	return c.animationEffect
}

// SetAnimationEffect sets the animation effect with validation
func (c *Config) SetAnimationEffect(effect string) error {
	if !IsValidEffect(effect) {
		return fmt.Errorf("invalid animation effect: %s\nAvailable effects: %s", effect, strings.Join(AvailableEffects, ", "))
	}
	c.animationEffect = effect
	return nil
}

// GetAnimationTheme resolves sysc-shell's current named theme when following is enabled.
func (c *Config) GetAnimationTheme() string {
	if c.followShellTheme {
		if name, err := readShellThemeSelection(); err == nil && IsValidTheme(name) {
			return name
		}
	}
	return c.animationTheme
}

// SetFollowShellTheme enables or disables following the current sysc-shell theme.
func (c *Config) SetFollowShellTheme(follow bool) {
	c.followShellTheme = follow
}

func readShellThemeSelection() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(configDir, "sysc-shell", "shell-theme")
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 64 {
		return "", fmt.Errorf("shell theme selection is not a small regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, 65))
	if err != nil {
		return "", err
	}
	if len(data) > 64 {
		return "", fmt.Errorf("shell theme selection exceeds 64 bytes")
	}
	return strings.TrimSpace(string(data)), nil
}

// GetAnimationFile returns the custom animation file path
func (c *Config) GetAnimationFile() string {
	return c.animationFile
}

// GetAnimationDatetime returns whether datetime overlay is enabled
func (c *Config) GetAnimationDatetime() bool {
	return c.animationDatetime
}

// GetDatetimePosition returns the datetime overlay position (top, center, bottom)
func (c *Config) GetDatetimePosition() string {
	return c.datetimePosition
}

// SetAnimationFile sets the custom artwork, or clears it when path is empty.
// It refuses what GetScreensaverCommand would refuse later, and any character
// that would read back from the config file as something else.
func (c *Config) SetAnimationFile(path string) error {
	if path == "" {
		c.animationFile = ""
		return nil
	}
	if strings.TrimSpace(path) != path || strings.ContainsFunc(path, unicode.IsControl) || strings.Contains(path, "$") {
		return fmt.Errorf("artwork path cannot hold control characters, a dollar sign, or spaces at either end: %q", path)
	}
	if home := os.Getenv("HOME"); strings.HasPrefix(path, "~/") && filepath.IsAbs(home) {
		path = filepath.Join(home, path[2:])
	}
	path = filepath.Clean(path)
	if !isSafePath(path) {
		return fmt.Errorf("artwork must be under ~/.local/share, ~/.config, /usr/share or /usr/local/share: %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("cannot read artwork: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("artwork is not a file: %s", path)
	}
	c.animationFile = path
	return nil
}

// SetAnimationDatetime shows or hides the date and time overlay.
func (c *Config) SetAnimationDatetime(show bool) {
	c.animationDatetime = show
}

// SetDatetimePosition sets where the date and time appear.
func (c *Config) SetDatetimePosition(position string) error {
	switch strings.ToLower(position) {
	case "top", "center", "bottom":
		c.datetimePosition = strings.ToLower(position)
	case "centre":
		c.datetimePosition = "center"
	default:
		return fmt.Errorf("invalid position %q: must be top, center or bottom", position)
	}
	return nil
}

// GetDatetimeInterval returns how often datetime should refresh.
func (c *Config) GetDatetimeInterval() time.Duration {
	return c.datetimeInterval
}

// SetAnimationTheme sets the animation theme with validation
func (c *Config) SetAnimationTheme(theme string) error {
	if !IsValidTheme(theme) {
		return fmt.Errorf("invalid animation theme: %s\nAvailable themes: %s", theme, strings.Join(AvailableThemes, ", "))
	}
	c.animationTheme = theme
	c.followShellTheme = false
	return nil
}

// IsValidEffect checks if the effect is valid
func IsValidEffect(effect string) bool {
	for _, e := range AvailableEffects {
		if e == effect {
			return true
		}
	}
	return false
}

// IsValidTheme checks if the theme is valid
func IsValidTheme(theme string) bool {
	for _, t := range AvailableThemes {
		if t == theme {
			return true
		}
	}
	return false
}

// isSafeIdentifier checks if a string contains only safe characters (alphanumeric, hyphens, underscores)
// This prevents shell metacharacters and command injection
func isSafeIdentifier(s string) bool {
	// Allow: letters, numbers, hyphens, underscores
	// Block: shell metacharacters like ; | & $ ( ) ` < > etc.
	matched, _ := regexp.MatchString(`^[a-zA-Z0-9_-]+$`, s)
	return matched
}

// isSafePath checks if a file path is absolute and within allowed directories
func isSafePath(path string) bool {
	// Must be absolute path
	if !filepath.IsAbs(path) {
		return false
	}

	// Clean the path to resolve any .. or . components
	cleanPath := filepath.Clean(path)

	// Only allow paths under user's home, /usr/share, /usr/local/share
	homeDir := os.Getenv("HOME")

	// Start with system-wide paths (always allowed)
	allowedPrefixes := []string{
		"/usr/share",
		"/usr/local/share",
	}

	// Only add home-based paths if HOME is set and valid
	if homeDir != "" && filepath.IsAbs(homeDir) {
		allowedPrefixes = append(allowedPrefixes,
			filepath.Join(homeDir, ".local", "share"),
			filepath.Join(homeDir, ".config"),
		)
	}

	for _, prefix := range allowedPrefixes {
		// The match must respect a path-component boundary: "/usr/shareX" is
		// not inside "/usr/share" even though it shares the textual prefix.
		if cleanPath == prefix || strings.HasPrefix(cleanPath, prefix+string(filepath.Separator)) {
			return true
		}
	}

	return false
}

func supportsNativeDateTimeEffect(effect string) bool {
	switch effect {
	case "matrix-art", "rain-art", "beam-text":
		return true
	default:
		return false
	}
}

func datetimeOverlayBlockedEffect(effect string) bool {
	switch effect {
	case "fire-text":
		return true
	default:
		return false
	}
}

// ShouldCycleAnimations returns whether animations should be cycled
func (c *Config) ShouldCycleAnimations() bool {
	return c.cycleAnimations
}

// GetCycleInterval returns the animation cycle interval duration
func (c *Config) GetCycleInterval() time.Duration {
	return c.cycleInterval
}

// SetCycleInterval sets the animation cycle interval
func (c *Config) SetCycleInterval(intervalStr string) error {
	duration, err := parseDuration(intervalStr)
	if err != nil {
		return err
	}
	if duration <= 0 {
		return fmt.Errorf("cycle interval must be positive")
	}
	c.cycleInterval = duration
	return nil
}

// IsTerminalKitty returns whether to use kitty terminal
func (c *Config) IsTerminalKitty() bool {
	return c.terminalKitty
}

// SetTerminalKitty sets the terminal preference
func (c *Config) SetTerminalKitty(kitty bool) {
	c.terminalKitty = kitty
}

// IsTerminalFullscreen returns whether to use fullscreen mode
func (c *Config) IsTerminalFullscreen() bool {
	return c.terminalFullscreen
}

// SetTerminalFullscreen sets the fullscreen preference
func (c *Config) SetTerminalFullscreen(fullscreen bool) {
	c.terminalFullscreen = fullscreen
}

// GetTerminalLauncher returns the command to launch the terminal
func (c *Config) GetTerminalLauncher() string {
	if c.terminalKitty {
		return "kitty"
	}
	return "xterm"
}

// GetTerminalArgs returns the arguments for the terminal launcher
func (c *Config) GetTerminalArgs() []string {
	args := []string{}

	if c.terminalFullscreen {
		args = append(args, "--start-as=fullscreen")
	}

	return args
}

// GetScreensaverCommand returns the command and arguments to launch the screensaver
// Returns (terminal, args, error) where terminal is the executable and args are its arguments
func (c *Config) GetScreensaverCommand() (string, []string, error) {
	terminal := c.GetTerminalLauncher()
	effect := c.GetAnimationEffect()
	theme := c.GetAnimationTheme()
	file := c.GetAnimationFile()

	// Validate effect name (prevent command injection)
	if !isSafeIdentifier(effect) {
		return "", nil, fmt.Errorf("invalid animation effect: %s (contains unsafe characters)", effect)
	}

	// Validate theme name (prevent command injection)
	if !isSafeIdentifier(theme) {
		return "", nil, fmt.Errorf("invalid animation theme: %s (contains unsafe characters)", theme)
	}

	// Find display binary
	displayBinary, err := FindDisplayBinary()
	if err != nil {
		return "", nil, err
	}

	// Build arguments array
	args := c.GetTerminalArgs()
	args = append(args, "--class", "sysc-walls-screensaver")
	args = append(args, displayBinary, "--effect", effect, "--theme", theme)

	// Add custom file path if specified and valid
	if file != "" {
		if !isSafePath(file) {
			return "", nil, fmt.Errorf("invalid animation file path: %s (must be absolute path in allowed directory)", file)
		}
		args = append(args, "--file", file)
	}

	// Add datetime flags if enabled.
	datetime := c.GetAnimationDatetime()
	if datetime {
		if datetimeOverlayBlockedEffect(effect) {
			fmt.Fprintf(os.Stderr, "Warning: DateTime disabled for effect '%s'\n", effect)
		} else {
			args = append(args, "--datetime")
			position := c.GetDatetimePosition()
			args = append(args, "--datetime-position", position)
			args = append(args, "--datetime-interval", formatDuration(c.GetDatetimeInterval()))
		}
	}

	args = append(args, "--fullscreen")

	return terminal, args, nil
}

// GetScreensaverCommandString returns the command as a string for logging purposes only
// DO NOT use this for execution - use GetScreensaverCommand() instead
func (c *Config) GetScreensaverCommandString() string {
	terminal, args, err := c.GetScreensaverCommand()
	if err != nil {
		return fmt.Sprintf("ERROR: %v", err)
	}
	parts := append([]string{terminal}, args...)
	return strings.Join(parts, " ")
}
