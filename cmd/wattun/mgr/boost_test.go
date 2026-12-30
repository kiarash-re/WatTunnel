package mgr

import (
	"bytes"
	"errors"
	"os"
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
			name: "v3 with abm and pni",
			cpuinfo: `processor	: 0
model name	: Intel(R) Xeon(R) CPU E5-2680 v4
flags		: fpu vme de pse tsc msr pae mce cx8 apic sep mtrr pge mca cmov pat pse36 clflush mmx fxsr sse sse2 pni ssse3 cx16 sse4_1 sse4_2 movbe popcnt xsave avx f16c lahf_lm abm avx2 bmi1 bmi2 fma
`,
			want: 3,
		},
		{
			name: "v3 with lzcnt instead of abm",
			cpuinfo: `processor	: 0
flags		: fpu cx8 cmov mmx fxsr sse sse2 pni ssse3 cx16 sse4_1 sse4_2 movbe popcnt xsave avx f16c lahf_lm lzcnt avx2 bmi1 bmi2 fma
`,
			want: 3,
		},
		{
			name: "v2 only (no avx2/bmi2)",
			cpuinfo: `processor	: 0
flags		: fpu cx8 cmov mmx fxsr sse sse2 pni ssse3 cx16 sse4_1 sse4_2 popcnt lahf_lm avx xsave
`,
			want: 2,
		},
		{
			name: "missing pni (SSE3) drops to v1",
			cpuinfo: `processor	: 0
flags		: fpu cx8 cmov mmx fxsr sse sse2 ssse3 cx16 sse4_1 sse4_2 popcnt lahf_lm avx avx2 bmi1 bmi2 f16c fma abm movbe xsave
`,
			want: 1,
		},
		{
			name: "multi-processor intersection downgrades v3+v2 to v2",
			cpuinfo: `processor	: 0
flags		: fpu sse sse2 pni ssse3 cx16 sse4_1 sse4_2 movbe popcnt xsave avx f16c lahf_lm abm avx2 bmi1 bmi2 fma

processor	: 1
flags		: fpu sse sse2 pni ssse3 cx16 sse4_1 sse4_2 popcnt lahf_lm
`,
			want: 2,
		},
		{
			name: "multi-processor intersection downgrades v2+v1 to v1",
			cpuinfo: `processor	: 0
flags		: fpu sse sse2 pni ssse3 cx16 sse4_1 sse4_2 popcnt lahf_lm

processor	: 1
flags		: fpu sse sse2 lm
`,
			want: 1,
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
				return []byte("flags : cx16 lahf_lm pni popcnt sse4_1 sse4_2 ssse3\n"), nil
			}
			return nil, os.ErrNotExist
		},
	}
	if got := detectCPUMicroarch(); got != 2 {
		t.Errorf("detectCPUMicroarch fallback = %d, want 2", got)
	}
}

// ---- Debian/Ubuntu codename parsing ----

func TestParseOSReleaseCodename(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "Debian bookworm",
			content: "PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\nVERSION_CODENAME=bookworm\n",
			want:    "bookworm",
		},
		{
			name:    "Ubuntu noble quoted",
			content: "ID=ubuntu\nVERSION_CODENAME=\"noble\"\n",
			want:    "noble",
		},
		{
			name:    "missing codename",
			content: "PRETTY_NAME=\"Debian GNU/Linux\"\nID=debian\n",
			want:    "",
		},
		{
			name:    "unsafe codename rejected",
			content: "VERSION_CODENAME=\"bookworm; rm -rf /\"\n",
			want:    "",
		},
		{
			name:    "slash codename rejected",
			content: "VERSION_CODENAME=\"../etc/passwd\"\n",
			want:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseOSReleaseCodename(tc.content); got != tc.want {
				t.Errorf("parseOSReleaseCodename() = %q, want %q", got, tc.want)
			}
		})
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
		{"empty output rejected as unknown", "", false, false, "unknown"},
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

func TestDetectVirtWithoutSystemdDetectVirt(t *testing.T) {
	oldEnv := bEnv
	t.Cleanup(func() { bEnv = oldEnv })

	t.Run("missing systemd-detect-virt and no DMI returns unknown/ineligible", func(t *testing.T) {
		bEnv = boostEnv{
			fileExists: func(string) bool { return false },
			lookPath:   func(string) (string, error) { return "", errors.New("not found") },
			readFile:   func(string) ([]byte, error) { return nil, os.ErrNotExist },
		}
		allowed, kind, _ := detectVirt()
		if allowed || kind != "unknown" {
			t.Errorf("got (%v, %q), want (false, unknown)", allowed, kind)
		}
	})

	t.Run("WSL osrelease marker rejected", func(t *testing.T) {
		bEnv = boostEnv{
			fileExists: func(string) bool { return false },
			lookPath:   func(string) (string, error) { return "", errors.New("not found") },
			readFile: func(p string) ([]byte, error) {
				if p == "/proc/sys/kernel/osrelease" {
					return []byte("5.15.153.1-microsoft-standard-WSL2\n"), nil
				}
				return nil, os.ErrNotExist
			},
		}
		allowed, kind, _ := detectVirt()
		if allowed || kind != "wsl" {
			t.Errorf("got (%v, %q), want (false, wsl)", allowed, kind)
		}
	})

	t.Run("cgroup lxc marker rejected", func(t *testing.T) {
		bEnv = boostEnv{
			fileExists: func(string) bool { return false },
			lookPath:   func(string) (string, error) { return "", errors.New("not found") },
			readFile: func(p string) ([]byte, error) {
				if p == "/proc/1/cgroup" {
					return []byte("0::/lxc/101\n"), nil
				}
				return nil, os.ErrNotExist
			},
		}
		allowed, kind, _ := detectVirt()
		if allowed || kind != "lxc" {
			t.Errorf("got (%v, %q), want (false, lxc)", allowed, kind)
		}
	})

	t.Run("DMI KVM proof allowed when systemd-detect-virt absent", func(t *testing.T) {
		bEnv = boostEnv{
			fileExists: func(string) bool { return false },
			lookPath:   func(string) (string, error) { return "", errors.New("not found") },
			readFile: func(p string) ([]byte, error) {
				if p == "/sys/class/dmi/id/product_name" {
					return []byte("Standard PC (Q35 + ICH9, 2009) KVM\n"), nil
				}
				return nil, os.ErrNotExist
			},
		}
		allowed, kind, _ := detectVirt()
		if !allowed || kind != "kvm" {
			t.Errorf("got (%v, %q), want (true, kvm)", allowed, kind)
		}
	})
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

func TestDetectSecureBootUnknownOnEFI(t *testing.T) {
	oldEnv := bEnv
	t.Cleanup(func() { bEnv = oldEnv })

	bEnv = boostEnv{
		fileExists: func(p string) bool { return p == "/sys/firmware/efi" },
		glob:       func(string) ([]string, error) { return nil, nil },
		lookPath:   func(string) (string, error) { return "", errors.New("no mokutil") },
	}
	if got := detectSecureBoot(); got != sbUnknown {
		t.Errorf("detectSecureBoot() on EFI without readable state = %v, want sbUnknown", got)
	}
}

// ---- Pre-flight matrix ----

func makeEligibleEnv(t *testing.T, virt, ldOut string, sb secureBootState) boostEnv {
	t.Helper()
	files := map[string][]byte{
		"/proc/sys/net/ipv4/tcp_congestion_control": []byte("bbr\n"),
		"/proc/sys/net/core/default_qdisc":          []byte("fq\n"),
		"/proc/sys/net/core/rmem_max":               []byte("67108864\n"),
		"/proc/sys/net/core/wmem_max":               []byte("67108864\n"),
		"/proc/sys/kernel/osrelease":                []byte("6.8.0-49-generic\n"),
		"/etc/os-release":                           []byte("ID=debian\nVERSION_CODENAME=bookworm\n"),
	}
	if sb == sbEnabled {
		files["/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"] = []byte{0x06, 0x00, 0x00, 0x00, 0x01}
	} else if sb == sbDisabled {
		files["/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"] = []byte{0x06, 0x00, 0x00, 0x00, 0x00}
	}

	return boostEnv{
		goos:   func() string { return "linux" },
		goarch: func() string { return "amd64" },
		readFile: func(path string) ([]byte, error) {
			if b, ok := files[path]; ok {
				return b, nil
			}
			return nil, os.ErrNotExist
		},
		glob: func(pattern string) ([]string, error) {
			if strings.Contains(pattern, "SecureBoot") && sb != sbUnknown {
				return []string{"/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"}, nil
			}
			return nil, nil
		},
		fileExists: func(path string) bool {
			if path == "/sys/firmware/efi" {
				return true
			}
			_, ok := files[path]
			return ok
		},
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
		runCmd: func(name string, args ...string) error { return nil },
		runShell: func(script string) error {
			// Simulate gpg --dearmor writing the staged tmp keyring file.
			if strings.Contains(script, xanmodKeyringPath+".tmp") {
				files[xanmodKeyringPath+".tmp"] = []byte("fake-gpg-key-bytes")
			}
			return nil
		},
		writeFile: func(path string, data []byte, perm os.FileMode) error {
			files[path] = append([]byte(nil), data...)
			return nil
		},
		chmodFile: func(path string, perm os.FileMode) error { return nil },
		renameFile: func(oldpath, newpath string) error {
			b, ok := files[oldpath]
			if !ok {
				return os.ErrNotExist
			}
			files[newpath] = b
			delete(files, oldpath)
			return nil
		},
		mkdirAll: func(path string, perm os.FileMode) error { return nil },
		removeFile: func(path string) error {
			delete(files, path)
			return nil
		},
		isContainer: func() bool { return false },
		reboot:      func() error { return nil },
	}
}

func TestBBRv3Preflight(t *testing.T) {
	oldEnv := bEnv
	t.Cleanup(func() { bEnv = oldEnv })

	t.Run("eligible KVM x86-64-v3", func(t *testing.T) {
		bEnv = makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n  x86-64-v2 (supported, searched)\n", sbDisabled)
		pf := bbrv3Preflight()
		if !pf.Eligible || pf.Package != "linux-xanmod-lts-x64v3" || pf.Virt != "kvm" || pf.CPULevel != 3 || pf.Codename != "bookworm" || pf.SecureBoot != sbDisabled {
			t.Fatalf("unexpected preflight: %+v", pf)
		}
	})

	t.Run("eligible bare-metal x86-64-v2 with Secure Boot enabled", func(t *testing.T) {
		bEnv = makeEligibleEnv(t, "none", "  x86-64-v2 (supported, searched)\n", sbEnabled)
		pf := bbrv3Preflight()
		if !pf.Eligible || pf.Package != "linux-xanmod-lts-x64v2" || pf.Virt != "bare-metal" || pf.CPULevel != 2 || pf.SecureBoot != sbEnabled {
			t.Fatalf("unexpected preflight: %+v", pf)
		}
	})

	t.Run("rejected missing codename", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		origRead := e.readFile
		e.readFile = func(p string) ([]byte, error) {
			if p == "/etc/os-release" {
				return []byte("ID=debian\n"), nil
			}
			return origRead(p)
		}
		bEnv = e
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "codename") {
			t.Fatalf("expected codename rejection, got %+v", pf)
		}
	})

	t.Run("rejected ARM64", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		e.goarch = func() string { return "arm64" }
		bEnv = e
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "arm64") {
			t.Fatalf("expected arm64 rejection, got %+v", pf)
		}
	})

	t.Run("rejected LXC container", func(t *testing.T) {
		bEnv = makeEligibleEnv(t, "lxc", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "lxc") {
			t.Fatalf("expected lxc rejection, got %+v", pf)
		}
	})

	t.Run("rejected non-APT distro", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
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
		e := makeEligibleEnv(t, "kvm", "  x86-64-v2\n", sbDisabled)
		origRead := e.readFile
		e.readFile = func(path string) ([]byte, error) {
			if path == "/proc/cpuinfo" {
				return []byte("flags : fpu sse sse2 lm\n"), nil
			}
			return origRead(path)
		}
		bEnv = e
		pf := bbrv3Preflight()
		if pf.Eligible || !strings.Contains(pf.Reason, "x86-64-v2") {
			t.Fatalf("expected CPU level rejection, got %+v", pf)
		}
	})

	t.Run("already running BBRv3", func(t *testing.T) {
		e := makeEligibleEnv(t, "kvm", "", sbDisabled)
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

	written := map[string]string{}
	var ranAPT, rebooted bool

	e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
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

	e := makeEligibleEnv(t, "kvm", "", sbDisabled)
	origExists := e.fileExists
	e.fileExists = func(path string) bool {
		if path == boostSysctl() {
			return true
		}
		return origExists(path)
	}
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

// ---- BBRv3 install flow safety (codename, Secure Boot, atomic staging/rollback, boostApply error, reboot) ----

func TestBoostInstallBBRv3Flow(t *testing.T) {
	oldEnv, oldP, oldOut, oldErr, oldNI, oldIn := bEnv, P, Stdout, Stderr, NonInteractive, In
	t.Cleanup(func() { bEnv, P, Stdout, Stderr, NonInteractive, In = oldEnv, oldP, oldOut, oldErr, oldNI, oldIn })
	InitColor(false, 0)

	tmp := t.TempDir()
	P.Conf = tmp
	P.Prefix = "wattest"
	P.Sandbox = true

	t.Run("non-interactive install uses codename repo, stages atomically, preserves sysctl, does not reboot", func(t *testing.T) {
		NonInteractive = true
		var shells []string
		rebooted := false

		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		origShell := e.runShell
		e.runShell = func(script string) error {
			shells = append(shells, script)
			return origShell(script)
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
		repoBytes, err := bEnv.readFile(xanmodRepoListPath)
		if err != nil {
			t.Fatalf("expected repo file installed: %v", err)
		}
		wantRepo := "deb [signed-by=/usr/share/keyrings/xanmod-archive-keyring.gpg] http://deb.xanmod.org bookworm main\n"
		if string(repoBytes) != wantRepo {
			t.Errorf("repo list = %q, want %q", string(repoBytes), wantRepo)
		}
		keyBytes, err := bEnv.readFile(xanmodKeyringPath)
		if err != nil || len(keyBytes) == 0 {
			t.Errorf("expected non-empty keyring installed, err=%v", err)
		}
		sysctlBytes, err := bEnv.readFile(boostSysctl())
		if err != nil || !strings.Contains(string(sysctlBytes), "net.core.default_qdisc = fq") {
			t.Errorf("missing boost sysctl after BBRv3 install")
		}
		joined := strings.Join(shells, "\n")
		if !strings.Contains(joined, "xanmod-archive-keyring.gpg.tmp") || !strings.Contains(joined, "linux-xanmod-lts-x64v3") {
			t.Errorf("expected staged keyring + x64v3 install commands, got:\n%s", joined)
		}
	})

	t.Run("atomic rollback restores previous keyring/repo on apt-get update failure", func(t *testing.T) {
		NonInteractive = true
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		// Pre-populate existing files to verify backup & restore.
		_ = e.writeFile(xanmodKeyringPath, []byte("old-key"), 0o644)
		_ = e.writeFile(xanmodRepoListPath, []byte("old-repo\n"), 0o644)
		e.runCmd = func(name string, args ...string) error {
			if name == "apt-get" && len(args) > 0 && args[0] == "update" {
				return errors.New("404 Not Found")
			}
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		if rc := boostCmd("--bbrv3", "--yes"); rc == 0 {
			t.Fatalf("expected failure on apt-get update error")
		}
		if got, _ := bEnv.readFile(xanmodKeyringPath); string(got) != "old-key" {
			t.Errorf("keyring not rolled back: got %q, want %q", string(got), "old-key")
		}
		if got, _ := bEnv.readFile(xanmodRepoListPath); string(got) != "old-repo\n" {
			t.Errorf("repo list not rolled back: got %q, want %q", string(got), "old-repo\n")
		}
	})

	t.Run("atomic rollback removes newly created files on apt-get install failure", func(t *testing.T) {
		NonInteractive = true
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		origShell := e.runShell
		e.runShell = func(script string) error {
			if strings.Contains(script, "apt-get install") {
				return errors.New("dpkg error")
			}
			return origShell(script)
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		if rc := boostCmd("--bbrv3", "--yes"); rc == 0 {
			t.Fatalf("expected failure on apt-get install error")
		}
		if bEnv.fileExists(xanmodKeyringPath) {
			t.Error("newly created keyring should be removed on rollback")
		}
		if bEnv.fileExists(xanmodRepoListPath) {
			t.Error("newly created repo list should be removed on rollback")
		}
	})

	t.Run("Secure Boot enabled refuses in non-interactive mode", func(t *testing.T) {
		NonInteractive = true
		aptCalled := false
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbEnabled)
		e.runShell = func(script string) error {
			aptCalled = true
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		rc := boostCmd("--bbrv3", "--yes")
		if rc == 0 {
			t.Fatalf("expected non-zero rc with Secure Boot enabled in non-interactive mode")
		}
		if aptCalled {
			t.Error("APT must not be touched when Secure Boot blocks install")
		}
		if !strings.Contains(out.String(), "Secure Boot") {
			t.Errorf("expected Secure Boot warning, got:\n%s", out.String())
		}
	})

	t.Run("Secure Boot unknown on EFI refuses in non-interactive mode", func(t *testing.T) {
		NonInteractive = true
		aptCalled := false
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbUnknown)
		e.runShell = func(script string) error {
			aptCalled = true
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		rc := boostCmd("--bbrv3", "--yes")
		if rc == 0 {
			t.Fatalf("expected non-zero rc with unknown Secure Boot in non-interactive mode")
		}
		if aptCalled {
			t.Error("APT must not be touched when unknown Secure Boot blocks install")
		}
		if !strings.Contains(out.String(), "could not be determined") {
			t.Errorf("expected unknown Secure Boot warning, got:\n%s", out.String())
		}
	})

	t.Run("Secure Boot unknown interactive warns and cancels on N", func(t *testing.T) {
		NonInteractive = false
		In = strings.NewReader("n\n")
		aptCalled := false
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbUnknown)
		e.runShell = func(script string) error {
			aptCalled = true
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		rc := boostCmd("--bbrv3")
		if rc != 0 {
			t.Fatalf("expected rc=0 on interactive cancel, got %d", rc)
		}
		if aptCalled {
			t.Error("APT must not be touched when user declines unknown Secure Boot")
		}
		if !strings.Contains(out.String(), "Cancelled.") {
			t.Errorf("expected Cancelled message, got:\n%s", out.String())
		}
	})

	t.Run("boostApply failure stops before reboot prompt", func(t *testing.T) {
		NonInteractive = false
		In = strings.NewReader("y\ny\n") // confirm install; reboot should never be reached
		rebooted := false
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		origWrite := e.writeFile
		e.writeFile = func(path string, data []byte, perm os.FileMode) error {
			if path == boostSysctl() {
				return errors.New("read-only filesystem")
			}
			return origWrite(path, data, perm)
		}
		e.reboot = func() error {
			rebooted = true
			return nil
		}
		bEnv = e

		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		rc := boostCmd("--bbrv3")
		if rc == 0 {
			t.Fatalf("expected non-zero rc when boostApply fails")
		}
		if rebooted {
			t.Error("must not reboot when boostApply fails")
		}
		if strings.Contains(out.String(), "preserved "+boostSysctl()) {
			t.Error("must not claim sysctl was preserved when boostApply failed")
		}
	})

	t.Run("interactive reboot decline skips reboot; accept triggers reboot", func(t *testing.T) {
		NonInteractive = false
		rebooted := false
		e := makeEligibleEnv(t, "kvm", "  x86-64-v3 (supported, searched)\n", sbDisabled)
		e.reboot = func() error {
			rebooted = true
			return nil
		}
		bEnv = e

		// Decline reboot (y to install, n to reboot)
		In = strings.NewReader("yn")
		var out bytes.Buffer
		Stdout, Stderr = &out, &out
		if rc := boostCmd("--bbrv3"); rc != 0 {
			t.Fatalf("decline reboot rc = %d, out:\n%s", rc, out.String())
		}
		if rebooted {
			t.Error("reboot should not run when user declines")
		}

		// Accept reboot (y to install, y to reboot)
		In = strings.NewReader("yy")
		out.Reset()
		if rc := boostCmd("--bbrv3"); rc != 0 {
			t.Fatalf("accept reboot rc = %d, out:\n%s", rc, out.String())
		}
		if !rebooted {
			t.Error("reboot should run when user explicitly confirms")
		}
	})

	t.Run("boost --status and invalid args", func(t *testing.T) {
		NonInteractive = true
		bEnv = makeEligibleEnv(t, "kvm", "", sbDisabled)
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
	})
}
