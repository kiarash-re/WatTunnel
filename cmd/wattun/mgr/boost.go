package mgr

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Kernel boost & optional BBRv3 (XanMod LTS kernel) installer.
// `wattun boost auto` is strictly reboot-free and applies only sysctl tuning
// (BBR + fq + 64 MiB buffers). BBRv3 via XanMod LTS is an explicit, safety-checked
// choice in interactive `wattun boost`, TUI Settings -> Kernel boost, or `wattun boost --bbrv3`.

const (
	xanmodKeyURL       = "https://dl.xanmod.org/archive.key"
	xanmodKeyringPath  = "/usr/share/keyrings/xanmod-archive-keyring.gpg"
	xanmodRepoListPath = "/etc/apt/sources.list.d/xanmod-release.list"
)

// secureBootState represents EFI Secure Boot verification state.
type secureBootState int

const (
	sbDisabled secureBootState = iota
	sbEnabled
	sbUnknown
)

// boostEnv holds all host probes and side-effecting operations so every
// pre-flight check and boost flow can be unit-tested without touching the host.
type boostEnv struct {
	goos        func() string
	goarch      func() string
	readFile    func(path string) ([]byte, error)
	glob        func(pattern string) ([]string, error)
	fileExists  func(path string) bool
	lookPath    func(file string) (string, error)
	cmdOutput   func(name string, args ...string) ([]byte, error)
	runCmd      func(name string, args ...string) error
	runShell    func(script string) error
	writeFile   func(path string, data []byte, perm os.FileMode) error
	chmodFile   func(path string, perm os.FileMode) error
	renameFile  func(oldpath, newpath string) error
	mkdirAll    func(path string, perm os.FileMode) error
	removeFile  func(path string) error
	isContainer func() bool
	reboot      func() error
}

func liveBoostEnv() boostEnv {
	return boostEnv{
		goos:       func() string { return runtime.GOOS },
		goarch:     func() string { return runtime.GOARCH },
		readFile:   os.ReadFile,
		glob:       filepath.Glob,
		fileExists: fileExists,
		lookPath:   exec.LookPath,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
		runCmd: func(name string, args ...string) error {
			c := exec.Command(name, args...)
			c.Stdout = Stdout
			c.Stderr = Stderr
			return c.Run()
		},
		runShell: func(script string) error {
			c := exec.Command("sh", "-c", script)
			c.Stdout = Stdout
			c.Stderr = Stderr
			return c.Run()
		},
		writeFile:   os.WriteFile,
		chmodFile:   os.Chmod,
		renameFile:  os.Rename,
		mkdirAll:    os.MkdirAll,
		removeFile:  os.Remove,
		isContainer: isContainer,
		reboot: func() error {
			if _, err := exec.LookPath("systemctl"); err == nil {
				return exec.Command("systemctl", "reboot").Run()
			}
			return exec.Command("reboot").Run()
		},
	}
}

var bEnv boostEnv

func init() {
	bEnv = liveBoostEnv()
}

func boostSysctl() string { return "/etc/sysctl.d/99-" + P.Prefix + "-boost.conf" }
func boostOff() string    { return filepath.Join(P.Conf, ".boost-off") }

func boostCmd(args ...string) int {
	// Support `--bbrv3` (with optional `--yes`/`-y`) regardless of flag order.
	if hasFlag(args, "--bbrv3") || hasFlag(args, "bbrv3") {
		for _, a := range args {
			if a != "--bbrv3" && a != "bbrv3" && a != "--yes" && a != "-y" {
				Err("Usage: " + P.Self + " boost [--status|--undo|--yes|--bbrv3]")
				return 1
			}
		}
		return boostInstallBBRv3(hasFlag(args, "--yes") || hasFlag(args, "-y"))
	}

	a := arg(args, 0)
	switch a {
	case "":
		if NonInteractive {
			if boostApply() != nil {
				return 1
			}
		} else {
			boostMenu()
		}
	case "--status", "-s", "status":
		boostStatus(Stdout)
	case "--undo", "-u", "undo":
		boostUndo()
	case "--yes", "-y", "apply":
		if boostApply() != nil {
			return 1
		}
	case "auto": // installer and update: strictly reboot-free, applies sysctl only
		if !bEnv.fileExists(boostOff()) && !bEnv.isContainer() {
			old := Stdout
			Stdout = io.Discard
			_ = boostApply()
			Stdout = old
		}
	default:
		Err("Usage: " + P.Self + " boost [--status|--undo|--yes|--bbrv3]")
		return 1
	}
	return 0
}

func boostMenu() {
	sel := 0
	ClearScreen()
	for {
		pf := bbrv3Preflight()
		stdDesc := "BBRv1, fq, 64 MiB buffers (instant, no reboot)"
		if pf.AlreadyV3 {
			stdDesc = "BBRv3 active, fq, 64 MiB buffers (instant, no reboot)"
		}
		bbrv3Item := Item{Label: "BBRv3 (XanMod LTS kernel)"}
		switch {
		case pf.AlreadyV3:
			bbrv3Item.Desc = GRN + "BBRv3 active" + RST + GRY + " · already running on this kernel" + RST
		case pf.Eligible:
			extra := ""
			if pf.SecureBoot == sbEnabled {
				extra = " · " + YEL + "Secure Boot enabled" + RST + GRY
			} else if pf.SecureBoot == sbUnknown {
				extra = " · " + YEL + "Secure Boot unknown" + RST + GRY
			}
			bbrv3Item.Desc = GRN + "recommended" + RST + GRY + " · " + pf.Package + extra + " (requires reboot)" + RST
		default:
			bbrv3Item.Off = true
			bbrv3Item.Desc = "unavailable · " + pf.Reason
		}

		items := []Item{
			{Label: "Standard boost", Desc: stdDesc},
			bbrv3Item,
			{Label: "Restore defaults", Desc: "remove the boost sysctl and reload kernel defaults"},
		}
		i, k := Choose(func(w io.Writer) { Title(w, "Kernel boost", ""); boostStatus(w); fmt.Fprintln(w) }, items, &sel, []string{"⏎", "run", "esc", "back"}, 0)
		if k == "esc" || k == "q" || k == "eof" || k == "0" {
			return
		}
		if i < 0 {
			continue
		}
		fmt.Fprintln(Stdout)
		switch i {
		case 0:
			_ = boostApply()
		case 1:
			boostInstallBBRv3(false)
		case 2:
			if Confirm("Restore default kernel sysctl values?", true) {
				boostUndo()
			}
		}
		Pause()
		ClearScreen()
	}
}

func sysctlGet(k string) string {
	b, err := bEnv.readFile("/proc/sys/" + strings.ReplaceAll(k, ".", "/"))
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}

// ---- BBR version detection ----

// parseBBRVersion returns 3 when BBRv3 is detected, 1 for BBRv1, or 0 if unknown.
func parseBBRVersion(modinfoOut, sysModuleVer, kernelRelease string) int {
	if v := parseMajorVersion(extractModinfoField(modinfoOut, "version")); v > 0 {
		if v >= 3 {
			return 3
		}
		return v
	}
	if v := parseMajorVersion(sysModuleVer); v > 0 {
		if v >= 3 {
			return 3
		}
		return v
	}
	// XanMod 6.x+ kernels compile BBRv3 in (CONFIG_TCP_CONG_BBR=y) even when
	// modinfo has no separate .ko module version line.
	rel := strings.ToLower(strings.TrimSpace(kernelRelease))
	if strings.Contains(rel, "xanmod") && parseMajorVersion(rel) >= 6 {
		return 3
	}
	if strings.TrimSpace(modinfoOut) != "" {
		return 1
	}
	return 0
}

func extractModinfoField(out, field string) string {
	prefix := strings.ToLower(field) + ":"
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(l), prefix) {
			return strings.TrimSpace(l[len(prefix):])
		}
	}
	return ""
}

func parseMajorVersion(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	v, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0
	}
	return v
}

func detectBBRVersion() int {
	var modinfoOut, sysVer, kernRel string
	if b, err := bEnv.readFile("/sys/module/tcp_bbr/version"); err == nil {
		sysVer = string(b)
	}
	if out, err := bEnv.cmdOutput("modinfo", "tcp_bbr"); err == nil {
		modinfoOut = string(out)
	}
	if b, err := bEnv.readFile("/proc/sys/kernel/osrelease"); err == nil {
		kernRel = string(b)
	}
	return parseBBRVersion(modinfoOut, sysVer, kernRel)
}

func bbrv3Active() bool {
	return sysctlGet("net.ipv4.tcp_congestion_control") == "bbr" && detectBBRVersion() >= 3
}

func kernelBoostSummary() string {
	if bbrv3Active() {
		return "BBRv3 active, fq, 64 MiB buffers"
	}
	return "BBR, fq, 64 MiB buffers"
}

func bbrStatusDisplay(cc string, ver int) string {
	if cc == "bbr" {
		if ver >= 3 {
			return GRN + "bbr (BBRv3 active)" + RST
		}
		if ver == 1 {
			return "bbr (BBRv1)"
		}
	}
	return cc
}

// ---- BBRv3 pre-flight safety checks ----

// bbrv3PreflightResult describes host eligibility for installing XanMod LTS (BBRv3).
type bbrv3PreflightResult struct {
	Eligible   bool
	AlreadyV3  bool
	Virt       string
	Arch       string
	Codename   string
	CPULevel   int
	Package    string
	SecureBoot secureBootState
	Reason     string
}

// classifyVirt determines whether the host can install and boot a custom kernel.
// Explicit bare metal ("none") and full VMs (kvm, qemu, vmware, xen, microsoft,
// oracle, bochs, bhyve, amazon, etc.) are allowed; containers (lxc, openvz,
// docker, podman, wsl, etc.) and unknown/empty outputs are cleanly rejected.
func classifyVirt(detectVirtOut string, hasContainerMarker bool) (allowed bool, kind string, reason string) {
	v := strings.ToLower(strings.TrimSpace(detectVirtOut))
	switch v {
	case "lxc", "lxc-libvirt", "openvz", "docker", "podman", "wsl",
		"systemd-nspawn", "rkt", "proot", "pouch", "container-other", "jail", "chroot":
		return false, v, fmt.Sprintf("container environment (%s) cannot install or boot a custom kernel", v)
	}
	if hasContainerMarker {
		if v == "" || v == "none" {
			v = "container"
		}
		return false, v, fmt.Sprintf("container environment (%s) cannot install or boot a custom kernel", v)
	}
	switch v {
	case "none":
		return true, "bare-metal", ""
	case "":
		return false, "unknown", "could not verify virtualization environment (systemd-detect-virt unavailable)"
	case "kvm", "qemu", "vmware", "xen", "microsoft", "hyperv", "oracle",
		"bochs", "bhyve", "amazon", "zvm", "uml", "parallels", "acrn", "qnx",
		"apple", "sre", "google":
		return true, v, ""
	default:
		return false, v, fmt.Sprintf("unsupported virtualization (%s) for custom kernel installation", v)
	}
}

// detectContainerMarker inspects common container/WSL files and procfs markers.
// Returns the detected container kind or "" when none are found.
func detectContainerMarker() string {
	if bEnv.fileExists("/.dockerenv") {
		return "docker"
	}
	if bEnv.fileExists("/run/.containerenv") {
		return "podman"
	}
	if bEnv.fileExists("/proc/user_beancounters") || (bEnv.fileExists("/proc/vz") && !bEnv.fileExists("/proc/bc")) {
		return "openvz"
	}
	if b, err := bEnv.readFile("/proc/sys/kernel/osrelease"); err == nil {
		rel := strings.ToLower(string(b))
		if strings.Contains(rel, "microsoft") || strings.Contains(rel, "wsl") {
			return "wsl"
		}
	}
	if b, err := bEnv.readFile("/proc/1/cgroup"); err == nil {
		cg := strings.ToLower(string(b))
		switch {
		case strings.Contains(cg, "lxc"):
			return "lxc"
		case strings.Contains(cg, "docker"):
			return "docker"
		case strings.Contains(cg, "kubepods"):
			return "container"
		case strings.Contains(cg, "containerd"):
			return "containerd"
		}
	}
	if b, err := bEnv.readFile("/proc/1/environ"); err == nil {
		for _, entry := range strings.Split(string(b), "\x00") {
			if val, ok := strings.CutPrefix(entry, "container="); ok && val != "" {
				return strings.ToLower(val)
			}
		}
	}
	return ""
}

// detectVirtFromDMI checks /sys/hypervisor/type and DMI product/vendor strings
// for positive evidence of a full VM when systemd-detect-virt is unavailable.
func detectVirtFromDMI() string {
	if b, err := bEnv.readFile("/sys/hypervisor/type"); err == nil {
		h := strings.ToLower(strings.TrimSpace(string(b)))
		if h == "xen" {
			return "xen"
		}
	}
	var dmi strings.Builder
	for _, p := range []string{"/sys/class/dmi/id/product_name", "/sys/class/dmi/id/sys_vendor"} {
		if b, err := bEnv.readFile(p); err == nil {
			dmi.WriteString(" ")
			dmi.WriteString(strings.ToLower(string(b)))
		}
	}
	s := dmi.String()
	switch {
	case strings.Contains(s, "kvm"):
		return "kvm"
	case strings.Contains(s, "qemu"):
		return "qemu"
	case strings.Contains(s, "vmware"):
		return "vmware"
	case strings.Contains(s, "virtualbox"), strings.Contains(s, "innotek"):
		return "oracle"
	case strings.Contains(s, "microsoft"), strings.Contains(s, "hyper-v"):
		return "microsoft"
	case strings.Contains(s, "xen"):
		return "xen"
	case strings.Contains(s, "amazon"), strings.Contains(s, "ec2"):
		return "amazon"
	case strings.Contains(s, "bochs"):
		return "bochs"
	case strings.Contains(s, "bhyve"):
		return "bhyve"
	case strings.Contains(s, "google"):
		return "google"
	case strings.Contains(s, "parallels"):
		return "parallels"
	}
	return ""
}

func detectVirt() (allowed bool, kind string, reason string) {
	marker := detectContainerMarker()
	if _, err := bEnv.lookPath("systemd-detect-virt"); err == nil {
		isCont := marker != ""
		if _, err := bEnv.cmdOutput("systemd-detect-virt", "--container", "-q"); err == nil {
			isCont = true
		}
		// systemd-detect-virt exits 1 with stdout "none" on bare metal, so inspect output regardless of err.
		out, _ := bEnv.cmdOutput("systemd-detect-virt")
		trimmed := strings.TrimSpace(string(out))
		if trimmed != "" {
			return classifyVirt(trimmed, isCont)
		}
		if isCont {
			if marker == "" {
				marker = "container"
			}
			return classifyVirt(marker, true)
		}
	}
	if marker != "" {
		return classifyVirt(marker, true)
	}
	if dmiVirt := detectVirtFromDMI(); dmiVirt != "" {
		return classifyVirt(dmiVirt, false)
	}
	return classifyVirt("", false)
}

// ---- Debian/Ubuntu suite codename detection ----

// isValidCodename verifies that a Debian/Ubuntu suite codename is a safe
// lowercase alphanumeric token (e.g. "bookworm", "trixie", "jammy", "noble").
func isValidCodename(s string) bool {
	if len(s) == 0 || len(s) > 32 {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// parseOSReleaseCodename extracts VERSION_CODENAME from /etc/os-release content.
func parseOSReleaseCodename(content string) string {
	for _, line := range strings.Split(content, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		val, ok := strings.CutPrefix(l, "VERSION_CODENAME=")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		val = strings.ToLower(strings.TrimSpace(val))
		if isValidCodename(val) {
			return val
		}
		return ""
	}
	return ""
}

func detectDistroCodename() string {
	if b, err := bEnv.readFile("/etc/os-release"); err == nil {
		if c := parseOSReleaseCodename(string(b)); c != "" {
			return c
		}
	}
	if _, err := bEnv.lookPath("lsb_release"); err == nil {
		if out, err := bEnv.cmdOutput("lsb_release", "-sc"); err == nil {
			c := strings.ToLower(strings.TrimSpace(string(out)))
			if isValidCodename(c) {
				return c
			}
		}
	}
	return ""
}

func xanmodRepoLine(codename string) string {
	return fmt.Sprintf("deb [signed-by=%s] http://deb.xanmod.org %s main\n", xanmodKeyringPath, codename)
}

// ---- CPU microarchitecture level detection ----

// parseLDMicroarch parses `/lib64/ld-linux-x86-64.so.2 --help` output for
// glibc-hwcaps x86-64-v2/v3/v4 support. Returns 3, 2, or 0 if not found.
func parseLDMicroarch(out string) int {
	level := 0
	for _, line := range strings.Split(out, "\n") {
		l := strings.ToLower(strings.TrimSpace(line))
		if !strings.Contains(l, "supported") {
			continue
		}
		switch {
		case strings.HasPrefix(l, "x86-64-v4"), strings.HasPrefix(l, "x86-64-v3"):
			if level < 3 {
				level = 3
			}
		case strings.HasPrefix(l, "x86-64-v2"):
			if level < 2 {
				level = 2
			}
		}
	}
	return level
}

// parseCPUInfoMicroarch parses `/proc/cpuinfo` flags as a fallback when ld.so
// does not report glibc-hwcaps, intersecting flags across ALL processors.
// Returns 3 for x86-64-v3, 2 for x86-64-v2, 1 for v1/below-v2, or 0 if no flags line was found.
func parseCPUInfoMicroarch(cpuinfo string) int {
	var common map[string]bool
	for _, line := range strings.Split(cpuinfo, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(strings.ToLower(k)) != "flags" {
			continue
		}
		cur := make(map[string]bool)
		for _, f := range strings.Fields(strings.ToLower(v)) {
			cur[f] = true
		}
		if common == nil {
			common = cur
		} else {
			for f := range common {
				if !cur[f] {
					delete(common, f)
				}
			}
		}
	}
	if len(common) == 0 {
		return 0
	}
	// x86-64-v2 requires SSE3 (pni), SSSE3, SSE4.1, SSE4.2, POPCNT, LAHF/SAHF, CMPXCHG16B.
	v2 := []string{"cx16", "lahf_lm", "pni", "popcnt", "sse4_1", "sse4_2", "ssse3"}
	for _, req := range v2 {
		if !common[req] {
			return 1
		}
	}
	v3 := []string{"avx", "avx2", "bmi1", "bmi2", "f16c", "fma", "movbe", "xsave"}
	for _, req := range v3 {
		if !common[req] {
			return 2
		}
	}
	if !common["abm"] && !common["lzcnt"] {
		return 2
	}
	return 3
}

func xanmodPackageForLevel(level int) string {
	switch {
	case level >= 3:
		return "linux-xanmod-lts-x64v3"
	case level == 2:
		return "linux-xanmod-lts-x64v2"
	default:
		return ""
	}
}

func detectCPUMicroarch() int {
	for _, ld := range []string{"/lib64/ld-linux-x86-64.so.2", "/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2"} {
		if out, err := bEnv.cmdOutput(ld, "--help"); err == nil {
			if lvl := parseLDMicroarch(string(out)); lvl >= 2 {
				return lvl
			}
		}
	}
	if b, err := bEnv.readFile("/proc/cpuinfo"); err == nil {
		return parseCPUInfoMicroarch(string(b))
	}
	return 0
}

// ---- Secure Boot detection ----

// parseEFISecureBoot parses the 5-byte EFI variable payload from
// `/sys/firmware/efi/efivars/SecureBoot-*` (4 attribute bytes + 1 state byte).
func parseEFISecureBoot(data []byte) (enabled bool, known bool) {
	if len(data) < 5 {
		return false, false
	}
	return data[4] == 1, true
}

// parseMokutilSBState parses `mokutil --sb-state` output.
func parseMokutilSBState(out string) (enabled bool, known bool) {
	l := strings.ToLower(out)
	if strings.Contains(l, "secureboot enabled") {
		return true, true
	}
	if strings.Contains(l, "secureboot disabled") {
		return false, true
	}
	return false, false
}

func detectSecureBoot() secureBootState {
	efiPresent := bEnv.fileExists("/sys/firmware/efi")
	if matches, err := bEnv.glob("/sys/firmware/efi/efivars/SecureBoot-*"); err == nil {
		for _, m := range matches {
			if b, err := bEnv.readFile(m); err == nil {
				if en, known := parseEFISecureBoot(b); known {
					if en {
						return sbEnabled
					}
					return sbDisabled
				}
			}
		}
	}
	if _, err := bEnv.lookPath("mokutil"); err == nil {
		if out, err := bEnv.cmdOutput("mokutil", "--sb-state"); err == nil {
			if en, known := parseMokutilSBState(string(out)); known {
				if en {
					return sbEnabled
				}
				return sbDisabled
			}
		}
	}
	if efiPresent {
		return sbUnknown
	}
	return sbDisabled
}

func bbrv3Preflight() bbrv3PreflightResult {
	res := bbrv3PreflightResult{
		Arch: bEnv.goarch(),
	}
	if bbrv3Active() {
		res.AlreadyV3 = true
		res.Eligible = true
		return res
	}
	if bEnv.goos() != "linux" {
		res.Reason = "XanMod BBRv3 kernel requires Linux (host OS is " + bEnv.goos() + ")"
		return res
	}
	okVirt, virtKind, virtReason := detectVirt()
	res.Virt = virtKind
	if !okVirt {
		res.Reason = virtReason
		return res
	}
	if res.Arch != "amd64" && res.Arch != "x86_64" {
		res.Reason = "XanMod BBRv3 kernel is x86_64 (amd64) only; this host is " + res.Arch
		return res
	}
	if _, err := bEnv.lookPath("apt-get"); err != nil {
		res.Reason = "XanMod APT repository requires Debian or Ubuntu (apt-get not found)"
		return res
	}
	codename := detectDistroCodename()
	if codename == "" {
		res.Reason = "could not determine Debian/Ubuntu suite codename from /etc/os-release or lsb_release"
		return res
	}
	res.Codename = codename
	lvl := detectCPUMicroarch()
	res.CPULevel = lvl
	pkg := xanmodPackageForLevel(lvl)
	if pkg == "" {
		res.Reason = "CPU does not support x86-64-v2 or x86-64-v3 (required by XanMod LTS)"
		return res
	}
	res.Package = pkg
	res.SecureBoot = detectSecureBoot()
	res.Eligible = true
	return res
}

// ---- BBRv3 installation flow ----

func boostInstallBBRv3(yes bool) int {
	pf := bbrv3Preflight()
	if pf.AlreadyV3 {
		Ok("BBRv3 is already active on this kernel.")
		if !bEnv.fileExists(boostSysctl()) {
			if boostApply() != nil {
				return 1
			}
		}
		return 0
	}
	if !pf.Eligible {
		Err("BBRv3 (XanMod LTS) is not available on this host: " + pf.Reason)
		Hint("You can still apply standard boost (BBRv1 + fq + 64 MiB buffers): " + P.Self + " boost --yes")
		return 1
	}

	Panel(Stdout, "BBRv3 (XanMod LTS kernel)",
		KV(11, "host", fmt.Sprintf("%s · x86_64 (x86-64-v%d)", pf.Virt, pf.CPULevel)),
		KV(11, "package", pf.Package),
		KV(11, "apt repo", fmt.Sprintf("http://deb.xanmod.org (%s main)", pf.Codename)),
		KV(11, "keyring", xanmodKeyringPath),
		KV(11, "sysctl", boostSysctl()+" (fq, bbr, 64 MiB buffers)"))

	switch pf.SecureBoot {
	case sbEnabled:
		fmt.Fprintln(Stdout)
		Warn("EFI Secure Boot is ENABLED on this host.")
		Warn("XanMod kernels are unsigned for Secure Boot — this server may fail to boot unless Secure Boot is disabled in UEFI/BIOS or a MOK key is enrolled.")
		if NonInteractive {
			Err("Refusing to install unsigned XanMod kernel while Secure Boot is enabled in non-interactive mode.")
			return 1
		}
		if !Confirm("Continue installing unsigned XanMod kernel despite Secure Boot?", false) {
			Warn("Cancelled.")
			return 0
		}
	case sbUnknown:
		fmt.Fprintln(Stdout)
		Warn("EFI firmware detected, but Secure Boot state could not be determined.")
		Warn("XanMod kernels are unsigned for Secure Boot — if Secure Boot is enabled, this server may fail to boot unless it is disabled in UEFI/BIOS or a MOK key is enrolled.")
		if NonInteractive {
			Err("Refusing to install unsigned XanMod kernel while EFI Secure Boot state is unknown in non-interactive mode.")
			return 1
		}
		if !Confirm("Continue installing unsigned XanMod kernel with unknown Secure Boot state?", false) {
			Warn("Cancelled.")
			return 0
		}
	}

	if !yes && !NonInteractive {
		fmt.Fprintln(Stdout)
		if !Confirm("Install "+pf.Package+" and apply WatTunnel sysctl tuning? (requires reboot)", true) {
			Warn("Cancelled.")
			return 0
		}
	}

	fmt.Fprintln(Stdout)
	if err := installXanmodRepoAndKernel(pf.Package, pf.Codename); err != nil {
		Err("BBRv3 installation failed: " + err.Error())
		return 1
	}

	// Ensure WatTunnel's 99-wattun-boost.conf sysctl tuning is written and preserved.
	if err := boostApply(); err != nil {
		Err("Installed " + pf.Package + ", but applying " + boostSysctl() + " failed: " + err.Error())
		Hint("Fix sysctl configuration and run '" + P.Self + " boost --yes' before rebooting.")
		return 1
	}
	Ok("Installed " + pf.Package + " and preserved " + boostSysctl() + ".")
	Hint("A reboot is required to boot into the XanMod LTS kernel and activate BBRv3.")

	if NonInteractive {
		Hint("Non-interactive mode: skipping automatic reboot. Run 'reboot' when ready.")
		return 0
	}
	fmt.Fprintln(Stdout)
	if Confirm("Reboot now to activate the BBRv3 kernel?", false) {
		Ok("Rebooting...")
		if err := bEnv.reboot(); err != nil {
			Err("Reboot command failed: " + err.Error())
			Hint("Run 'reboot' manually.")
			return 1
		}
	} else {
		Hint("Reboot skipped. Run 'reboot' when ready to activate BBRv3.")
	}
	return 0
}

func installXanmodRepoAndKernel(pkg, codename string) error {
	if !isValidCodename(codename) {
		return fmt.Errorf("invalid Debian/Ubuntu suite codename %q", codename)
	}

	// Ensure curl/wget, gpg, and ca-certificates are installed for APT keyring setup.
	_, hasCurl := bEnv.lookPath("curl")
	_, hasWget := bEnv.lookPath("wget")
	_, hasGPG := bEnv.lookPath("gpg")
	if hasGPG != nil || (hasCurl != nil && hasWget != nil) {
		Say("  Installing prerequisites (ca-certificates, curl, gnupg)...")
		if err := bEnv.runCmd("apt-get", "update"); err != nil {
			return fmt.Errorf("apt-get update: %w", err)
		}
		if err := bEnv.runShell("DEBIAN_FRONTEND=noninteractive apt-get install -y ca-certificates curl gnupg"); err != nil {
			return fmt.Errorf("installing prerequisites: %w", err)
		}
		_, hasCurl = bEnv.lookPath("curl")
	}

	if err := bEnv.mkdirAll(filepath.Dir(xanmodKeyringPath), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(xanmodKeyringPath), err)
	}
	if err := bEnv.mkdirAll(filepath.Dir(xanmodRepoListPath), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(xanmodRepoListPath), err)
	}

	tmpKeyPath := xanmodKeyringPath + ".tmp"
	tmpRepoPath := xanmodRepoListPath + ".tmp"
	defer func() {
		_ = bEnv.removeFile(tmpKeyPath)
		_ = bEnv.removeFile(tmpRepoPath)
	}()

	// Stage the XanMod PGP keyring to a temp file, validate non-empty, and chmod 0644.
	Say("  Adding XanMod PGP keyring...")
	var keyCmd string
	if hasCurl == nil {
		keyCmd = fmt.Sprintf("curl -fsSL %s | gpg --dearmor --yes -o %s", xanmodKeyURL, tmpKeyPath)
	} else {
		keyCmd = fmt.Sprintf("wget -qO - %s | gpg --dearmor --yes -o %s", xanmodKeyURL, tmpKeyPath)
	}
	if err := bEnv.runShell(keyCmd); err != nil {
		return fmt.Errorf("fetching XanMod PGP key: %w", err)
	}
	keyData, err := bEnv.readFile(tmpKeyPath)
	if err != nil || len(keyData) == 0 {
		return fmt.Errorf("downloaded XanMod PGP keyring is empty or unreadable")
	}
	if err := bEnv.chmodFile(tmpKeyPath, 0o644); err != nil {
		return fmt.Errorf("chmod %s: %w", tmpKeyPath, err)
	}

	// Stage the APT repository list to a temp file.
	Say("  Configuring XanMod APT repository (" + codename + ")...")
	if err := bEnv.writeFile(tmpRepoPath, []byte(xanmodRepoLine(codename)), 0o644); err != nil {
		return fmt.Errorf("staging %s: %w", xanmodRepoListPath, err)
	}

	// Back up any pre-existing keyring/repo files so we can restore them on failure.
	var oldKey []byte
	hadOldKey := bEnv.fileExists(xanmodKeyringPath)
	if hadOldKey {
		oldKey, _ = bEnv.readFile(xanmodKeyringPath)
	}
	var oldRepo []byte
	hadOldRepo := bEnv.fileExists(xanmodRepoListPath)
	if hadOldRepo {
		oldRepo, _ = bEnv.readFile(xanmodRepoListPath)
	}

	rollback := func() {
		if hadOldKey {
			_ = bEnv.writeFile(xanmodKeyringPath, oldKey, 0o644)
		} else {
			_ = bEnv.removeFile(xanmodKeyringPath)
		}
		if hadOldRepo {
			_ = bEnv.writeFile(xanmodRepoListPath, oldRepo, 0o644)
		} else {
			_ = bEnv.removeFile(xanmodRepoListPath)
		}
	}

	// Atomically move staged files into place.
	if err := bEnv.renameFile(tmpKeyPath, xanmodKeyringPath); err != nil {
		rollback()
		return fmt.Errorf("installing keyring %s: %w", xanmodKeyringPath, err)
	}
	if err := bEnv.renameFile(tmpRepoPath, xanmodRepoListPath); err != nil {
		rollback()
		return fmt.Errorf("installing repo list %s: %w", xanmodRepoListPath, err)
	}

	Say("  Updating APT package index...")
	if err := bEnv.runCmd("apt-get", "update"); err != nil {
		rollback()
		return fmt.Errorf("apt-get update: %w", err)
	}

	Say("  Installing " + pkg + "...")
	if err := bEnv.runShell("DEBIAN_FRONTEND=noninteractive apt-get install -y " + pkg); err != nil {
		rollback()
		return fmt.Errorf("installing %s: %w", pkg, err)
	}
	return nil
}

// ---- status, apply, undo ----

func boostStatus(w io.Writer) {
	cc := sysctlGet("net.ipv4.tcp_congestion_control")
	ver := detectBBRVersion()
	Panel(w, "Kernel boost",
		KV(11, "boost", onOff(bEnv.fileExists(boostSysctl()))),
		KV(11, "congestion", bbrStatusDisplay(cc, ver)),
		KV(11, "qdisc", sysctlGet("net.core.default_qdisc")),
		KV(11, "rmem max", Human(parseF(sysctlGet("net.core.rmem_max")))),
		KV(11, "wmem max", Human(parseF(sysctlGet("net.core.wmem_max")))))
	if bEnv.isContainer() {
		warnLine(w, "Container environment: sysctl writes may be restricted.")
	}
	if dev := defaultDev(); dev != "" {
		if out, err := bEnv.cmdOutput("ethtool", "-i", dev); err == nil {
			for _, l := range strings.Split(string(out), "\n") {
				drv, ok := strings.CutPrefix(l, "driver: ")
				if !ok {
					continue
				}
				switch drv {
				case "e1000", "e1000e", "8139cp", "8139too", "rtl8139", "pcnet32", "ne2k-pci":
					warnLine(w, "Network card: "+drv+" (emulated). One CPU core handles every packet, which usually caps the server below 1 Gbit/s.")
					hintLine(w, "Ask your provider to switch this VPS to a virtio network card.")
				}
			}
		}
	}
}

const boostBody = `# WatTunnel High-Speed Transport Engine Tunables (/boost)
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
net.core.rmem_max = 67108864
net.core.wmem_max = 67108864
net.core.rmem_default = 33554432
net.core.wmem_default = 33554432
net.ipv4.tcp_rmem = 4096 87380 67108864
net.ipv4.tcp_wmem = 4096 65536 67108864
net.core.netdev_max_backlog = 100000
net.core.somaxconn = 65535
net.ipv4.tcp_max_syn_backlog = 65535
net.ipv4.tcp_slow_start_after_idle = 0
net.ipv4.tcp_fastopen = 3
`

func boostApply() error {
	if bEnv.isContainer() {
		Warn("Container environment detected. Sysctl writes may be restricted by the host.")
	}
	_ = bEnv.mkdirAll(filepath.Dir(boostSysctl()), 0o755)
	if err := bEnv.writeFile(boostSysctl(), []byte(boostBody), 0o644); err != nil {
		Err(err.Error())
		return err
	}
	_ = bEnv.runCmd("modprobe", "tcp_bbr")
	if err := bEnv.runCmd("sysctl", "-p", boostSysctl()); err != nil {
		if err2 := bEnv.runCmd("sysctl", "--system"); err2 != nil {
			Err("sysctl apply failed: " + err2.Error())
			return err2
		}
	}
	boostQdisc()
	_ = bEnv.removeFile(boostOff())
	Ok("Boost parameters written to " + boostSysctl() + " and applied.")
	boostStatus(Stdout)
	return nil
}

func boostUndo() {
	_ = bEnv.removeFile(boostSysctl())
	_ = bEnv.mkdirAll(P.Conf, 0o700)
	_ = bEnv.writeFile(boostOff(), nil, 0o600)
	_ = bEnv.runCmd("sysctl", "--system")
	Ok("Removed " + boostSysctl() + " and reloaded system defaults.")
	boostStatus(Stdout)
}

// boostQdisc puts the default-route interface on fq now; default_qdisc alone
// only covers interfaces created later. Someone's own shaping is left alone.
func boostQdisc() {
	if P.Sandbox {
		return
	}
	dev := defaultDev()
	if dev == "" {
		return
	}
	out, _ := bEnv.cmdOutput("tc", "qdisc", "show", "dev", dev, "root")
	cur := ""
	if f := strings.Fields(string(out)); len(f) > 1 {
		cur = f[1]
	}
	switch cur {
	case "mq":
		_ = bEnv.runCmd("tc", "qdisc", "replace", "dev", dev, "root", "mq")
	case "pfifo_fast", "pfifo", "fq_codel":
		_ = bEnv.runCmd("tc", "qdisc", "replace", "dev", dev, "root", "fq")
	}
}

func defaultDev() string {
	out, _ := bEnv.cmdOutput("ip", "route", "show", "default")
	f := strings.Fields(string(out))
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "dev" {
			return f[i+1]
		}
	}
	return ""
}

func isContainer() bool {
	if detectContainerMarker() != "" {
		return true
	}
	if exec.Command("systemd-detect-virt", "--container", "-q").Run() == nil {
		return true
	}
	f, err := os.OpenFile("/proc/sys/net/ipv4/tcp_congestion_control", os.O_WRONLY, 0)
	if err != nil {
		return true
	}
	f.Close()
	return false
}
