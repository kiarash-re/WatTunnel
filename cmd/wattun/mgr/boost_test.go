package mgr

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- CPU microarchitecture level detection ----

func TestParseLDMicroarch(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want int
		pkg  string
	}{
		{
			name: "x86-64-v3 supported",
			out: `Usage: /lib64/ld-linux-x86-64.so.2 [OPTION]... EXECUTABLE-FILE
Subdirectories of glibc-hwcaps directories, in priority order:
  x86-64-v4
  x86-64-v3 (supported, searched)
  x86-64-v2 (supported, searched)
`,
			want: 3,
			pkg:  "linux-xanmod-lts-x64v3",
		},
		{
			name: "x86-64-v4 supported maps to x64v3",
			out: `Subdirectories of glibc-hwcaps directories, in priority order:
  x86-64-v4 (supported, searched)
  x86-64-v3 (supported, searched)
  x86-64-v2 (supported, searched)
`,
			want: 3,
			pkg:  "linux-xanmod-lts-x64v3",
		},
		{
			name: "x86-64-v2 only",
			out: `Subdirectories of glibc-hwcaps directories, in priority order:
  x86-64-v4
  x86-64-v3
  x86-64-v2 (supported, searched)
`,
			want: 2,
			pkg:  "linux-xanmod-lts-x64v2",
		},
		{
			name: "x86-64-v1 / none supported",
			out: `Subdirectories of glibc-hwcaps directories, in priority order:
  x86-64-v4
  x86-64-v3
  x86-64-v2
`,
			want: 0,
			pkg:  "",
		},
		{
			name: "old glibc without hwcaps section",
			out:  "Usage: ld.so [OPTION]... EXECUTABLE-FILE\n",
			want: 0,
			pkg:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseLDMicroarch(tc.out)
			if got != tc.want {
				t.Errorf("parseLDMicroarch() = %d, want %d", got, tc.want)
			}
			if pkg := xanmodPackageForLevel(got); pkg != tc.pkg {
				t.Errorf("xanmodPackageForLevel(%d) = %q, want %q", got, pkg, tc.pkg)
			}
		})
	}
}

func TestParseCPUInfoMicroarch(t *testing.T) {
	cases := []struct {
		name    string
		cpuinfo string
		want    int
	}{
		{
			name: "v3 with abm",
			cpuinfo: `processor	: 0
model name	: Intel(R) Xeon(R) CPU E5-2680 v4
flags		: fpu vme de pse tsc msr pae mce cx8 apic sep mtrr pge mca cmov pat pse36 clflush mmx fxsr sse sse2 ssse3 cx16 sse4_1 sse4_2 movbe popcnt xsave avx f16c lahf_lm abm avx2 bmi1 bmi2 fma
`,
			want: 3,
		},
		{
			name: "v3 with lzcnt instead of abm",
			cpuinfo: `processor	: 0
flags		: fpu cx8 cmov mmx fxsr sse sse2 ssse3 cx16 sse4_1 sse4_2 movbe popcnt xsave avx f16c lahf_lm lzcnt avx2 bmi1 bmi2 fma
`,
			want: 3,
		},
		{
			name: "v2 only (no avx2/bmi2)",
			cpuinfo: `processor	: 0
flags		: fpu cx8 cmov mmx fxsr sse sse2 ssse3 cx16 sse4_1 sse4_2 popcnt lahf_lm avx xsave
`,
			want: 2,
		},
		{
			name: "v1 only (missing sse4_2/popcnt)",
			cpuinfo: `processor	: 0
flags		: fpu vme de pse tsc msr pae mce cx8 apic sep mtrr pge mca cmov pat pse36 clflush mmx fxsr sse sse2 lm
`,
			want: 1,
		},
		{
			name:    "empty or no flags",
			cpuinfo: "processor\t: 0\nmodel name\t: unknown\n",
			want:    0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseCPUInfoMicroarch(tc.cpuinfo); got != tc.want {
				t.Errorf("parseCPUInfoMicroarch() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDetectCPUMicroarchFallback(t *testing.T) {
	oldEnv := bEnv
	t.Cleanup(func() { bEnv = oldEnv })

	bEnv = boostEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			return nil, errors.New("no ld-linux")
		},
		readFile: func(path string) ([]byte, error) {
			if path == "/proc/cpuinfo" {
				return []byte("flags : cx16 lahf_lm popcnt sse4_1 sse4_2 ssse3\n"), nil
			}
			return nil, os.ErrNotExist
		},
	}
	if got := detectCPUMicroarch(); got != 2 {
		t.Errorf("detectCPUMicroarch fallback = %d, want 2", got)
	}
}

// ---- Virtualization eligibility check ----

func TestClassifyVirt(t *testing.T) {
	cases := []struct {
		name      string
		out       string
		hasMarker bool
		wantAllow bool
		wantKind  string
	}{
		{"bare metal none", "none\n", false, true, "bare-metal"},
		{"bare metal empty", "", false, true, "bare-metal"},
		{"kvm", "kvm\n", false, true, "kvm"},
		{"qemu", "qemu\n", false, true, "qemu"},
		{"vmware", "vmware\n", false, true, "vmware"},
		{"xen", "xen\n", false, true, "xen"},
		{"hyper-v microsoft", "microsoft\n", false, true, "microsoft"},
		{"oracle virtualbox", "oracle\n", false, true, "oracle"},
		{"amazon nitro", "amazon\n", false, true, "amazon"},
		{"lxc rejected", "lxc\n", false, false, "lxc"},
		{"lxc-libvirt rejected", "lxc-libvirt\n", false, false, "lxc-libvirt"},
		{"openvz rejected", "openvz\n", false, false, "openvz"},
		{"docker rejected", "docker\n", false, false, "docker"},
		{"podman rejected", "podman\n", false, false, "podman"},
		{"wsl rejected", "wsl\n", false, false, "wsl"},
		{"container marker overrides none", "none\n", true, false, "container"},
		{"container marker with docker", "docker\n", true, false, "docker"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed, kind, reason := classifyVirt(tc.out, tc.hasMarker)
			if allowed != tc.wantAllow || kind != tc.wantKind {
				t.Errorf("classifyVirt(%q, %v) = (%v, %q, %q), want (%v, %q)",
					tc.out, tc.hasMarker, allowed, kind, reason, tc.wantAllow, tc.wantKind)
			}
			if !allowed && reason == "" {
				t.Error("rejected virtualization must provide an exact reason")
			}
		})
	}
}

// ---- BBR version detection ----

func TestParseBBRVersion(t *testing.T) {
	cases := []struct {
		name      string
		modinfo   string
		sysVer    string
		kernelRel string
		want      int
	}{
		{
			name: "modinfo BBRv3",
			modinfo: `filename:       /lib/modules/6.12.10-x64v3-xanmod1/kernel/net/ipv4/tcp_bbr.ko
license:        Dual BSD/GPL
description:    TCP BBR (Bottleneck Bandwidth and RTT)
version:        3
`,
			want: 3,
		},
		{
			name: "modinfo BBRv3 semver",
			modinfo: `filename:       /lib/modules/6.12.10-xanmod1/kernel/net/ipv4/tcp_bbr.ko
version:        3.0
`,
			want: 3,
		},
		{
			name: "modinfo BBRv1 (no version field)",
			modinfo: `filename:       /lib/modules/6.8.0-49-generic/kernel/net/ipv4/tcp_bbr.ko
license:        Dual BSD/GPL
description:    TCP BBR (Bottleneck Bandwidth and RTT)
`,
			want: 1,
		},
		{
			name:   "sysfs module version 3",
			sysVer: "3\n",
			want:   3,
		},
		{
			name:      "builtin XanMod 6.x kernel without modinfo",
			kernelRel: "6.12.18-x64v3-xanmod1\n",
			want:      3,
		},
		{
			name:      "standard mainline kernel without modinfo",
			kernelRel: "6.8.0-49-generic\n",
			want:      0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseBBRVersion(tc.modinfo, tc.sysVer, tc.kernelRel); got != tc.want {
				t.Errorf("parseBBRVersion() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestBBRStatusDisplay(t *testing.T) {
	InitColor(false, 0)
	if got := bbrStatusDisplay("bbr", 3); got != "bbr (BBRv3 active)" {
		t.Errorf("bbrStatusDisplay(bbr, 3) = %q, want %q", got, "bbr (BBRv3 active)")
	}
	if got := bbrStatusDisplay("bbr", 1); got != "bbr (BBRv1)" {
		t.Errorf("bbrStatusDisplay(bbr, 1) = %q, want %q", got, "bbr (BBRv1)")
	}
	if got := bbrStatusDisplay("cubic", 0); got != "cubic" {
		t.Errorf("bbrStatusDisplay(cubic, 0) = %q, want %q", got, "cubic")
	}
}

// ---- Secure Boot detection parsing ----

func TestParseEFISecureBoot(t *testing.T) {
	if en, ok := parseEFISecureBoot([]byte{0x06, 0x00, 0x00, 0x00, 0x01}); !en || !ok {
		t.Errorf("expected enabled=true, known=true; got %v, %v", en, ok)
	}
	if en, ok := parseEFISecureBoot([]byte{0x06, 0x00, 0x00, 0x00, 0x00}); en || !ok {
		t.Errorf("expected enabled=false, known=true; got %v, %v", en, ok)
	}
	if en, ok := parseEFISecureBoot([]byte{0x01, 0x02}); en || ok {
		t.Errorf("short payload should be unknown; got %v, %v", en, ok)
	}
}

func TestParseMokutilSBState(t *testing.T) {
	if en, ok := parseMokutilSBState("SecureBoot enabled\n"); !en || !ok {
		t.Errorf("mokutil enabled: got %v, %v", en, ok)
	}
	if en, ok := parseMokutilSBState("SecureBoot disabled\n"); en || !ok {
		t.Errorf("mokutil disabled: got %v, %v", en, ok)
	}
	if en, ok := parseMokutilSBState("EFI variables are not supported on this system\n"); en || ok {
		t.Errorf("mokutil unsupported: got %v, %v", en, ok)
	}
}

// ---- Pre-flight matrix ----

func makeEligibleEnv(t *testing.T, virt, ldOut string, secureBoot bool) boostEnv {
	t.Helper()
	return boostEnv{
		goos:   func() string { return "linux" },
		goarch: func() string { return "amd64" },
		readFile: func(path string) ([]byte, error) {
			switch path {
			case "/proc/sys/net/ipv4/tcp_congestion_control":
				return []byte("bbr\n"), nil
			case "/proc/sys/net/core/default_qdisc":
				return []byte("fq\n"), nil
			case "/proc/sys/net/core/rmem_max", "/proc/sys/net/core/wmem_max":
				return []byte("67108864\n"), nil
			case "/proc/sys/kernel/osrelease":
				return []byte("6.8.0-49-generic\n"), nil
			case "/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c":
				if secureBoot {
					return []byte{0x06, 0x00, 0x00, 0x00, 0x01}, nil
				}
				return []byte{0x06, 0x00, 0x00, 0x00, 0x00}, nil
			}
			return nil, os.ErrNotExist
		},
		glob: func(pattern string) ([]string, error) {
			if strings.Contains(pattern, "SecureBoot") {
				return []string{"/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"}, nil
			}
			return nil, nil
		},
		fileExists: func(path string) bool { return false },
		lookPath: func(file string) (string, error) {
			switch file {
			case "systemd-detect-virt", "apt-get", "curl", "gpg":
				return "/usr/bin/" + file, nil
			}
			return "", errors.New("not found")
		},
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			switch {
			case name == "systemd-detect-virt" && len(args) > 0 && args[0] == "--container":
				if virt == "lxc" || virt == "docker" || virt == "openvz" {
					return nil, nil
				}
				return nil, errors.New("not container")
			case name == "systemd-detect-virt":
				if virt == "none" {
					return []byte("none\n"), errors.New("exit 1")
				}
				return []byte(virt + "\n"), nil
			case strings.Contains(name, "ld-linux-x86-64.so.2"):
				return []byte(ldOut), nil
			case name == "modinfo":
				return []byte("filename: tcp_bbr.ko\n"), nil
			}
			return nil, errors.New("not mocked")
		},
		runCmd:      func(name string, args ...string) error { return nil },
		runShell:    func(script string) error { return nil },
		writeFile:   func(path string, data []byte, perm os.FileMode) error { return nil },
		mkdirAll:    func(path string, perm os.FileMode) error { return nil },
		removeFile:  func(path string) error { return nil },
		isContainer: func() bool { return false },
		reboot:      func() error { return nil },
	}
}

func TestBBRv3Preflight(t *testing.T) {
	oldEnv := bEnv
	t.Cleanup(func() { bEnv = oldEnv })

	t.Run("eligible KVM x86-64-v3", func(t *testing.T) {
		bEnv = makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n  x86-64-v2 (supported, searched)\n", false)
		pf := bbrv3Preflight()
		if !pf.Eligible || pf.Package != "linux-xanmod-lts-x64v3" || pf.Virt != "kvm" || pf.CPULevel != 3 || pf.SecureBoot {
			t.Fatalf("unexpected preflight: %+v", pf)
		}
	})

	t.Run("eligible bare-metal x86-64-v2 with Secure Boot", func(t *testing.T) {
		bEnv = makeEligibleEnv(t, "none", "  x86-64-v2 (supported, searched)\n", true)
		pf := bbrv3Preflight()
		if !pf.Eligible || pf.Package != "linux-xanmod-lts-x64v2" || pf.Virt != "bare-metal" || pf.CPULevel != 2 || !pf.SecureBoot {
			t.Fatalf("unexpected preflight: %+v", pf)
		}
	})

	t.Run("rejected ARM64", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", false)
		e.goarch = func() string { return "arm64" }
		bEnv = e
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "arm64") {
			t.Fatalf("expected arm64 rejection, got %+v", pf)
		}
	})

	t.Run("rejected LXC container", func(t *testing.T) {
		bEnv = makeEligibleEnv(t, "lxc", "  x86-64-v3 (supported, searched)\n", false)
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "lxc") {
			t.Fatalf("expected lxc rejection, got %+v", pf)
		}
	})

	t.Run("rejected non-APT distro", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", false)
		e.lookPath = func(file string) (string, error) {
			if file == "systemd-detect-virt" {
				return "/usr/bin/systemd-detect-virt", nil
			}
			return "", errors.New("not found")
		}
		bEnv = e
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "apt-get") {
			t.Fatalf("expected apt-get rejection, got %+v", pf)
		}
	})

	t.Run("rejected unsupported CPU v1", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "  x86-64-v2\n", false)
		e.readFile = func(path string) ([]byte, error) {
			if path == "/proc/cpuinfo" {
				return []byte("flags : fpu sse sse2 lm\n"), nil
			}
			return nil, os.ErrNotExist
		}
		bEnv = e
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "x86-64-v2") {
			t.Fatalf("expected CPU level rejection, got %+v", pf)
		}
	})

	t.Run("already running BBRv3", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "", false)
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			if name == "modinfo" {
				return []byte("filename: tcp_bbr.ko\nversion:        3\n"), nil
			}
			return nil, errors.New("not mocked")
		}
		bEnv = e
		pf := bbrv3Preflight()
		if !pf.AlreadyV3 || !pf.Eligible {
			t.Fatalf("expected AlreadyV3=true, got %+v", pf)
		}
	})
}

// ---- boost auto remains reboot-free ----

func TestBoostAutoRemainsRebootFree(t *testing.T) {
	oldEnv, oldP, oldOut, oldErr := bEnv, P, Stdout, Stderr
	t.Cleanup(func() { bEnv, P, Stdout, Stderr = oldEnv, oldP, oldOut, oldErr })

	tmp := t.TempDir()
	P.Conf = tmp
	P.Prefix = "wattest"
	P.Sandbox = true

	var written map[string]string = map[string]string{}
	var ranAPT, rebooted bool

	e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", false)
	e.writeFile = func(path string, data []byte, perm os.FileMode) error {
		written[path] = string(data)
		return nil
	}
	e.runCmd = func(name string, args ...string) error {
		if name == "apt-get" {
			ranAPT = true
		}
		return nil
	}
	e.runShell = func(script string) error {
		if strings.Contains(script, "apt-get") || strings.Contains(script, "xanmod") {
			ranAPT = true
		}
		return nil
	}
	e.reboot = func() error {
		rebooted = true
		return nil
	}
	bEnv = e

	var out bytes.Buffer
	Stdout, Stderr = &out, &out

	rc := boostCmd("auto")
	if rc != 0 {
		t.Fatalf("boostCmd(auto) rc = %d, want 0", rc)
	}
	if ranAPT {
		t.Error("boost auto must NEVER touch APT or install a kernel")
	}
	if rebooted {
		t.Error("boost auto must NEVER reboot")
	}
	if _, ok := written[boostSysctl()]; !ok {
		t.Errorf("boost auto did not write sysctl file %s", boostSysctl())
	}
	if !strings.Contains(written[boostSysctl()], "net.ipv4.tcp_congestion_control = bbr") {
		t.Error("boost auto sysctl missing bbr")
	}
}

func TestBoostStatusReportsBBRv3Active(t *testing.T) {
	oldEnv := bEnv
	t.Cleanup(func() { bEnv = oldEnv })
	InitColor(false, 0)

	e := makeEligibleEnv(t, "kvm", "", false)
	e.fileExists = func(path string) bool { return path == boostSysctl() }
	e.cmdOutput = func(name string, args ...string) ([]byte, error) {
		if name == "modinfo" {
			return []byte("filename: tcp_bbr.ko\nversion:        3\n"), nil
		}
		return nil, errors.New("not mocked")
	}
	bEnv = e

	var buf bytes.Buffer
	boostStatus(&buf)
	if !strings.Contains(buf.String(), "BBRv3 active") {
		t.Errorf("boostStatus missing 'BBRv3 active':\n%s", buf.String())
	}
}

// ---- BBRv3 install flow safety (Secure Boot confirmation + no silent reboot) ----

func TestBoostInstallBBRv3Flow(t *testing.T) {
	oldEnv, oldP, oldOut, oldErr, oldNI, oldIn := bEnv, P, Stdout, Stderr, NonInteractive, In
	t.Cleanup(func() { bEnv, P, Stdout, Stderr, NonInteractive, In = oldEnv, oldP, oldOut, oldErr, oldNI, oldIn })
	InitColor(false, 0)

	tmp := t.TempDir()
	P.Conf = tmp
	P.Prefix = "wattest"
	P.Sandbox = true

	t.Run("non-interactive install writes repo, installs pkg, preserves sysctl, does not reboot", func(t *testing.T) {
		NonInteractive = true
		var shells []string
		written := map[string]string{}
		rebooted := false

		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", false)
		e.writeFile = func(path string, data []byte, perm os.FileMode) error {
			written[path] = string(data)
			return nil
		}
		e.runShell = func(script string) error {
			shells = append(shells, script)
			return nil
		}
		e.reboot = func() error {
			rebooted = true
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		rc := boostCmd("--bbrv3", "--yes")
		if rc != 0 {
			t.Fatalf("boostCmd(--bbrv3, --yes) rc = %d, out:\n%s", rc, out.String())
		}
		if rebooted {
			t.Error("must never silently reboot in non-interactive mode")
		}
		if !strings.Contains(written[xanmodRepoListPath], "deb.xanmod.org") {
			t.Errorf("missing xanmod repo list, got %q", written[xanmodRepoListPath])
		}
		if !strings.Contains(written[boostSysctl()], "net.core.default_qdisc = fq") {
			t.Errorf("missing boost sysctl after BBRv3 install")
		}
		joined := strings.Join(shells, "\n")
		if !strings.Contains(joined, "xanmod-archive-keyring.gpg") || !strings.Contains(joined, "linux-xanmod-lts-x64v3") {
			t.Errorf("expected keyring + x64v3 install commands, got:\n%s", joined)
		}
	})

	t.Run("Secure Boot enabled refuses in non-interactive mode", func(t *testing.T) {
		NonInteractive = true
		aptCalled := false
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", true)
		e.runShell = func(script string) error {
			aptCalled = true
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		rc := boostCmd("--bbrv3", "--yes")
		if rc == 0 {
			t.Fatalf("expected non-zero rc with Secure Boot in non-interactive mode")
		}
		if aptCalled {
			t.Error("APT must not be touched when Secure Boot blocks install")
		}
		if !strings.Contains(out.String(), "Secure Boot") {
			t.Errorf("expected Secure Boot warning, got:\n%s", out.String())
		}
	})

	t.Run("boost --status and invalid args", func(t *testing.T) {
		NonInteractive = true
		bEnv = makeEligibleEnv(t, "kvm", "", false)
		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		if rc := boostCmd("--status"); rc != 0 {
			t.Errorf("boost --status rc = %d", rc)
		}
		if rc := boostCmd("--bogus"); rc == 0 {
			t.Errorf("boost --bogus should fail")
		}
		if !strings.Contains(out.String(), "--bbrv3") {
			t.Errorf("usage error should mention --bbrv3: %s", out.String())
		}
		_ = filepath.Join(tmp, "dummy")
	})
}
