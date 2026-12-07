package sandbox

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// bwrapArity is the number of values after each flag BuildArgs emits
// ahead of the command. Parsing by arity, not by looking for flag-like
// strings, because a destination may be any string.
var bwrapArity = map[string]int{
	"--die-with-parent": 0, "--unshare-pid": 0, "--new-session": 0,
	"--unshare-net": 0, "--clearenv": 0,
	"--proc": 1, "--dev": 1, "--tmpfs": 1, "--cap-drop": 1, "--perms": 1,
	"--dir": 1, "--overlay-src": 1, "--ro-overlay": 1, "--tmp-overlay": 1,
	"--chdir": 1, "--bind": 2, "--ro-bind": 2, "--setenv": 2,
	"--overlay": 3,
}

type bwrapItem struct {
	flag string
	vals []string
}

// parseBwrap splits argv (starting at the bwrap binary) into flags up to
// and including --chdir, and returns the rest. ok is false on a flag
// BuildArgs never writes or a truncated flag.
func parseBwrap(argv []string) (items []bwrapItem, rest []string, ok bool) {
	if len(argv) == 0 {
		return nil, nil, false
	}
	i := 1 // argv[0] is bwrap
	for i < len(argv) {
		n, known := bwrapArity[argv[i]]
		if !known || i+1+n > len(argv) {
			return nil, nil, false
		}
		items = append(items, bwrapItem{argv[i], argv[i+1 : i+1+n]})
		i += 1 + n
		if argv[i-1-n] == "--chdir" {
			return items, argv[i:], true
		}
	}
	return nil, nil, false
}

func (it bwrapItem) key() string { return it.flag + " " + strings.Join(it.vals, "\x00") }

func isMountFlag(f string) bool {
	switch f {
	case "--bind", "--ro-bind", "--overlay", "--ro-overlay", "--tmp-overlay", "--tmpfs":
		return true
	}
	return false
}

// FuzzBuildArgs builds a Sandbox from the inputs and checks the argv.
// Properties are in docs/notes/419-fuzz-sandbox.md.
func FuzzBuildArgs(f *testing.F) {
	// Stubs on PATH so the checks do not depend on the host having nft
	// or pasta: only the names are looked up, nothing is run.
	bin := f.TempDir()
	for _, n := range []string{"bwrap", "pasta", "nft", "sh"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			f.Fatal(err)
		}
	}
	f.Setenv("PATH", bin)
	f.Setenv("ACPHOST_FUZZ_KEEP", "v1")
	root := f.TempDir()
	layer, upper, work := filepath.Join(root, "layer"), filepath.Join(root, "upper"), filepath.Join(root, "work")
	resolv := filepath.Join(root, "resolv.conf")
	for _, d := range []string{layer, upper, work} {
		if err := os.Mkdir(d, 0o755); err != nil {
			f.Fatal(err)
		}
	}
	if err := os.WriteFile(resolv, []byte("nameserver 10.0.0.1\n"), 0o644); err != nil {
		f.Fatal(err)
	}
	missing := filepath.Join(root, "missing")

	const (
		fOpenParents = 1 << iota
		fLookBwrap
		fLookPasta
		fMissingSkip
		fMissingFail
		fDNS
		fResolv
		fResolvMissing
		fOverlayRO
		fOverlayTmp
		fOverlayPersist
		fExtraRW
		fDirInRW
		fBackend
	)
	const (
		netNone  = 1 << 14
		netPasta = 2 << 14
		netRaw   = 3 << 14
	)
	// flags, network, roDst, rwDst, sub, hide, tmpfsDst, ovDst, deny,
	// dnsFwd, dnsHost, extra, keep, cmd
	f.Add(uint16(fDirInRW), "", "/ro", "/w", "", "/w/secret", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|fOpenParents|netNone), "", "/a/b", "/a/b/w", "/x", "/a/e/f", "/a/b/c/d", "/ov", "", "", "", "--x", "ACPHOST_FUZZ_KEEP\nNOPE", "agent")
	f.Add(uint16(fDirInRW|netPasta), "", "/ro", "/w", "", "/h", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|netPasta|fDNS|fResolv), "", "/ro", "/w", "", "/h", "/t", "/ov", "10.1.2.3/8\nfd00::/8\n192.0.2.1/32", "192.168.0.53", "127.0.0.53", "", "", "agent")
	f.Add(uint16(fDirInRW|netPasta|fDNS), "", "/ro", "/w", "", "/h", "/t", "/ov", "10.0.0.0/8", "10.0.0.53", "", "", "", "agent")
	f.Add(uint16(fDirInRW|netPasta|fLookPasta|fLookBwrap), "", "/ro", "/w", "", "/h", "/t", "/ov", "::/0", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|netRaw), "host", "/ro", "/w", "", "/h", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|netRaw), "vpn", "/ro", "/w", "", "/h", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|netRaw), "host", "/ro", "/w", "", "/h", "/t", "/ov", "10.0.0.0/8", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|fMissingSkip|fMissingFail), "", "/ro", "/w", "", "/h", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|fMissingSkip|fExtraRW|fResolvMissing), "", "/ro", "/w", "/in", "/h", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW|fOverlayRO|fOverlayTmp|fOverlayPersist|fBackend), "", "/ro", "/w", "", "/ov/x", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(0), "", "/ro", "/w", "/other", "/h", "/t", "/ov", "", "", "", "", "", "agent")
	f.Add(uint16(fDirInRW), "", "", "", "/..", "", "", "", "", "", "", "", "", "")

	f.Fuzz(func(t *testing.T, flags uint16, network, roDst, rwDst, sub, hide, tmpfsDst, ovDst, deny, dnsFwd, dnsHost, extra, keep, cmd string) {
		s := Sandbox{
			Bwrap: "/bin/bwrap",
			Pasta: "/bin/pasta",
			RO:    []Mount{{Src: root, Dst: roDst}},
			RW:    []Mount{{Src: root, Dst: rwDst}},
		}
		if flags&fLookBwrap != 0 {
			s.Bwrap = ""
		}
		if flags&fLookPasta != 0 {
			s.Pasta = ""
		}
		if flags&fBackend != 0 {
			s.Backend = "bubblewrap"
		}
		s.OpenParents = flags&fOpenParents != 0
		switch flags >> 14 {
		case 1:
			s.Network = "none"
		case 2:
			s.Network = "pasta"
		case 3:
			s.Network = network
		}
		if flags&fMissingSkip != 0 {
			s.RO = append(s.RO, Mount{Src: missing, Dst: "/skipped", SkipMissing: true})
		}
		if flags&fMissingFail != 0 {
			s.RO = append(s.RO, Mount{Src: missing, Dst: "/failed"})
		}
		if flags&fExtraRW != 0 {
			s.RW = append(s.RW, Mount{Src: root, Dst: rwDst + "/in"})
		}
		s.Tmpfs = []Mount{{Dst: tmpfsDst}}
		if hide != "" {
			s.Hide = []string{hide}
		}
		if flags&fOverlayRO != 0 {
			s.Overlay = append(s.Overlay, Overlay{Dst: ovDst, Layers: []string{layer}})
		}
		if flags&fOverlayTmp != 0 {
			s.Overlay = append(s.Overlay, Overlay{Dst: ovDst + "/t", Layers: []string{layer, root}, Mode: "tmp"})
		}
		if flags&fOverlayPersist != 0 {
			s.Overlay = append(s.Overlay, Overlay{Dst: ovDst + "/p", Layers: []string{layer}, Mode: "persist", Upper: upper, Work: work})
		}
		if deny != "" {
			s.Deny = strings.Split(deny, "\n")
		}
		if flags&fDNS != 0 {
			s.DNS = &DNS{Forward: dnsFwd, Host: dnsHost}
		}
		if flags&fResolv != 0 {
			s.ResolvConf = resolv
		}
		if flags&fResolvMissing != 0 {
			s.ResolvConf = missing
		}
		if extra != "" {
			s.ExtraArgs = strings.Split(extra, "\n")
		}
		if keep != "" {
			s.EnvKeep = strings.Split(keep, "\n")
		}
		dir := sub
		if flags&fDirInRW != 0 {
			dir = rwDst + sub
		}
		checkBuildArgs(t, s, cmd, []string{"-x", sub}, dir)
		checkPastaPrefix(t, s)
	})
}

func checkBuildArgs(t *testing.T, s Sandbox, cmd string, args []string, dir string) {
	t.Helper()
	argv, net, err := BuildArgs(s, cmd, args, dir)
	argv2, err2 := Args(s, cmd, args, dir)
	if (err == nil) != (err2 == nil) {
		t.Fatalf("BuildArgs err %v, Args err %v", err, err2)
	}
	if err != nil {
		if argv != nil || net != nil || argv2 != nil {
			t.Fatalf("error %v with argv %q, net %v, Args argv %q", err, argv, net, argv2)
		}
		return
	}
	if net == nil {
		t.Fatal("no error and no network result")
	}
	if !slices.Equal(argv, argv2) {
		t.Fatalf("BuildArgs %q, Args %q", argv, argv2)
	}

	// Network mode.
	pasta := s.Network == "pasta"
	switch s.Network {
	case "", "host":
		if net.Mode != "host" {
			t.Fatalf("network %q applied as %q", s.Network, net.Mode)
		}
	case "none", "pasta":
		if net.Mode != s.Network {
			t.Fatalf("network %q applied as %q", s.Network, net.Mode)
		}
	default:
		t.Fatalf("unknown network %q accepted", s.Network)
	}
	if !pasta && (len(s.Deny) > 0 || s.DNS != nil || net.Deny != nil || net.DNSForward != "" || net.DNSHost != "") {
		t.Fatalf("deny or dns accepted without pasta: %+v, %+v", s, net)
	}
	if net.ResolvConf != s.ResolvConf || (s.DNS != nil) != (net.DNSForward != "") {
		t.Fatalf("network result %+v for %+v", net, s)
	}

	// The binary that starts the argv: bwrap, or pasta with bwrap after
	// its prefix. The issue text says bwrap is always first; with pasta
	// it is not.
	start := 0
	if pasta {
		prefix, deny, err := PastaPrefix(s)
		if err != nil {
			t.Fatalf("BuildArgs ok, PastaPrefix: %v", err)
		}
		if !slices.Equal(argv[:len(prefix)], prefix) || !slices.Equal(deny, net.Deny) {
			t.Fatalf("prefix %q deny %q, argv %q net %+v", prefix, deny, argv, net)
		}
		start = len(prefix)
	}
	if start >= len(argv) {
		t.Fatalf("argv %q ends before bwrap", argv)
	}
	bwrap := s.Bwrap
	if bwrap == "" {
		bwrap = filepath.Join(os.Getenv("PATH"), "bwrap")
	}
	if argv[start] != bwrap {
		t.Fatalf("binary %q, want %q", argv[start], bwrap)
	}

	items, rest, ok := parseBwrap(argv[start:])
	if !ok {
		t.Fatalf("argv does not parse: %q", argv)
	}
	if len(items) < 6 {
		t.Fatalf("short argv %q", argv)
	}
	wantHead := []string{
		"--die-with-parent", "--unshare-pid", "--new-session",
		"--proc /proc", "--dev /dev", "--tmpfs /tmp",
	}
	for i, w := range wantHead {
		if got := strings.TrimSpace(items[i].key()); got != w {
			t.Fatalf("item %d = %q, want %q", i, got, w)
		}
	}
	count := func(flag string) (n int) {
		for _, it := range items {
			if it.flag == flag {
				n++
			}
		}
		return n
	}
	if want := b2i(s.Network == "none"); count("--unshare-net") != want {
		t.Fatalf("--unshare-net x%d for network %q", count("--unshare-net"), s.Network)
	}
	if want := b2i(pasta); count("--cap-drop") != want || count("--clearenv") != 1 {
		t.Fatalf("--cap-drop x%d, --clearenv x%d for network %q", count("--cap-drop"), count("--clearenv"), s.Network)
	}
	for _, it := range items {
		if it.flag == "--cap-drop" && it.vals[0] != "ALL" {
			t.Fatalf("--cap-drop %q", it.vals[0])
		}
	}

	// Writable mounts are exactly the RW mounts and the persist
	// overlays; nothing else (RO, tmpfs, hide, resolv_conf) is writable.
	var writable, wantWritable []string
	var ro, wantRO []string
	for _, it := range items {
		switch it.flag {
		case "--bind", "--overlay":
			writable = append(writable, it.key())
		case "--ro-bind":
			ro = append(ro, it.key())
		}
	}
	for _, m := range s.RW {
		wantWritable = append(wantWritable, (bwrapItem{"--bind", []string{m.Src, m.dst()}}).key())
	}
	for _, o := range s.Overlay {
		if o.Mode == "persist" {
			wantWritable = append(wantWritable, (bwrapItem{"--overlay", []string{filepath.Clean(o.Upper), filepath.Clean(o.Work), filepath.Clean(o.Dst)}}).key())
		}
	}
	for _, m := range s.RO {
		if _, err := os.Stat(m.Src); err == nil {
			wantRO = append(wantRO, (bwrapItem{"--ro-bind", []string{m.Src, m.dst()}}).key())
		}
	}
	slices.Sort(writable)
	slices.Sort(wantWritable)
	if !slices.Equal(writable, wantWritable) {
		t.Fatalf("writable mounts %q, want %q\nargv %q", writable, wantWritable, argv)
	}
	// The resolv_conf bind is the last --ro-bind, after the hides.
	resolvAt := -1
	if s.ResolvConf != "" {
		for i, it := range items {
			if it.flag == "--ro-bind" {
				resolvAt = i
			}
		}
		if resolvAt < 0 || items[resolvAt].vals[0] != s.ResolvConf {
			t.Fatalf("resolv_conf %s not the last ro-bind: %q", s.ResolvConf, argv)
		}
		wantRO = append(wantRO, (bwrapItem{"--ro-bind", []string{s.ResolvConf, resolvConfDst(etcResolvConf)}}).key())
	}
	slices.Sort(ro)
	slices.Sort(wantRO)
	if !slices.Equal(ro, wantRO) {
		t.Fatalf("ro mounts %q, want %q\nargv %q", ro, wantRO, argv)
	}

	// Hide: a tmpfs after every mount except the resolv_conf bind.
	for _, h := range s.Hide {
		h = filepath.Clean(h)
		at := -1
		for i, it := range items {
			if it.flag == "--tmpfs" && it.vals[0] == h && i > 5 {
				at = i
			}
		}
		if at < 0 {
			t.Fatalf("hide %s has no tmpfs: %q", h, argv)
		}
		for i, it := range items {
			if i != resolvAt && i > 5 && isMountFlag(it.flag) && it.flag != "--tmpfs" && i > at {
				t.Fatalf("mount %q after hide %s: %q", it.key(), h, argv)
			}
		}
	}

	// Env, chdir, extra args, command.
	var setenv []string
	for _, it := range items {
		if it.flag == "--setenv" {
			setenv = append(setenv, it.vals[0]+"="+it.vals[1])
		}
	}
	var wantEnv []string
	for _, k := range s.EnvKeep {
		if v, ok := os.LookupEnv(k); ok {
			wantEnv = append(wantEnv, k+"="+v)
		}
	}
	if !slices.Equal(setenv, wantEnv) {
		t.Fatalf("setenv %q, want %q", setenv, wantEnv)
	}
	cdir := filepath.Clean(dir)
	if last := items[len(items)-1]; last.flag != "--chdir" || last.vals[0] != cdir {
		t.Fatalf("last flag %+v, want chdir %s", last, cdir)
	}
	inRW := slices.ContainsFunc(s.RW, func(m Mount) bool { return within(cdir, m.dst()) })
	if !inRW {
		t.Fatalf("dir %s accepted outside every rw mount", cdir)
	}
	want := slices.Concat(s.ExtraArgs, []string{"--", cmd}, args)
	if !slices.Equal(rest, want) {
		t.Fatalf("tail %q, want %q", rest, want)
	}
}

func checkPastaPrefix(t *testing.T, s Sandbox) {
	t.Helper()
	prefix, cidrs, err := PastaPrefix(s)
	if err != nil {
		if prefix != nil || cidrs != nil {
			t.Fatalf("error %v with prefix %q, cidrs %q", err, prefix, cidrs)
		}
		return
	}
	if len(prefix) < 3 || prefix[0] == "" || !slices.Contains(prefix, "--config-net") {
		t.Fatalf("prefix %q", prefix)
	}
	if s.Pasta != "" && prefix[0] != s.Pasta {
		t.Fatalf("prefix starts %q, want %q", prefix[0], s.Pasta)
	}
	if got := slices.Contains(prefix, "--dns-forward"); got != (s.DNS != nil) {
		t.Fatalf("--dns-forward %v for dns %v: %q", got, s.DNS, prefix)
	}
	if len(s.Deny) == 0 {
		if cidrs != nil || prefix[len(prefix)-1] != "--" {
			t.Fatalf("no deny: cidrs %q, prefix %q", cidrs, prefix)
		}
		return
	}
	if len(cidrs) != len(s.Deny) {
		t.Fatalf("deny %q gave cidrs %q", s.Deny, cidrs)
	}
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(c)
		if err != nil || p.Masked() != p || p.String() != c {
			t.Fatalf("cidr %q is not a normalized prefix", c)
		}
	}
	// ... "--" sh -c script acphost-net nft rules
	if len(prefix) < 7 {
		t.Fatalf("deny prefix %q", prefix)
	}
	tail := prefix[len(prefix)-6:]
	if tail[0] != "sh" && !strings.HasSuffix(tail[0], "/sh") || tail[1] != "-c" || tail[3] != "acphost-net" ||
		!strings.HasSuffix(tail[4], "nft") || prefix[len(prefix)-7] != "--" {
		t.Fatalf("deny prefix tail %q", tail)
	}
	rules := tail[5]
	// The rules are one nft argument made of CIDRs the parser accepted:
	// nothing from the input but those characters.
	for _, r := range rules {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789 .:/,;{}", r) {
			t.Fatalf("rules hold %q: %q", r, rules)
		}
	}
	for _, c := range cidrs {
		if !strings.Contains(rules, c) {
			t.Fatalf("rules lack %s: %q", c, rules)
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
