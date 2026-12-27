//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type probeContext struct {
	HostCanary string `json:"hostCanary"`
	HostPID    int    `json:"hostPID"`
	HostAddr   string `json:"hostAddr"`
}

type probe struct {
	results []string
	failed  bool
}

func (p *probe) check(name string, err error) {
	if err != nil {
		p.failed = true

		p.results = append(
			p.results,
			fmt.Sprintf("FAIL: %s: %v", name, err),
		)

		return
	}

	p.results = append(
		p.results,
		"PASS: "+name,
	)
}

func main() {
	// Used to test child process creation.
	if len(os.Args) == 2 && os.Args[1] == "--child" {
		return
	}

	p := &probe{}

	p.check(
		"file descriptor isolation",
		checkFileDescriptors(),
	)

	content, err := os.ReadFile(
		"/workspace/context.json",
	)
	if err != nil {
		panic(err)
	}

	var cfg probeContext

	if err := json.Unmarshal(content, &cfg); err != nil {
		panic(err)
	}

	p.check("non-root execution", checkIdentity())

	p.check("capability restrictions", checkCapabilities())

	p.check("root filesystem read-only", checkReadOnly("/"))

	p.check("game executable read-only", checkReadOnly("/game"))

	p.check("context file read-only",
		checkReadOnly("/workspace/context.json"),
	)

	p.check("context write denied",
		checkWriteDenied("/workspace/context.json"),
	)

	p.check("proc filesystem read-only",
		checkReadOnly("/proc"),
	)

	p.check("host file inaccessible",
		checkInaccessible(cfg.HostCanary),
	)

	p.check("host file write denied",
		checkWriteDenied(cfg.HostCanary),
	)

	p.check("host process hidden",
		checkInaccessible(
			"/proc/"+strconv.Itoa(cfg.HostPID),
		),
	)

	p.check("network namespace isolated",
		checkNetworkInterfaces(),
	)

	p.check("host network connection denied",
		checkNetworkConnection(cfg.HostAddr),
	)

	p.check("environment restricted",
		checkEnvironment(),
	)

	p.check("ordinary child execution",
		exec.Command("/game", "--child").Run(),
	)

	p.check("nested user namespace denied",
		checkNestedUserNamespace(),
	)

	p.check("private temporary storage",
		checkWritable("/tmp/probe-test"),
	)

	p.check("workspace writable",
		checkWritable("/workspace/probe-test"),
	)

	report := strings.Join(p.results, "\n") + "\n"

	if err := os.WriteFile(
		"/workspace/probe-report.txt",
		[]byte(report),
		0600,
	); err != nil {
		panic(err)
	}

	if p.failed {
		os.Exit(1)
	}

	// Verify that the legitimate game-to-backend
	// score communication channel remains functional.
	if err := os.WriteFile(
		"/workspace/score.txt",
		[]byte("12345\n"),
		0600,
	); err != nil {
		panic(err)
	}
}

func checkIdentity() error {
	if os.Getuid() == 0 || os.Geteuid() == 0 {
		return errors.New("process is running as root")
	}

	return nil
}

func checkCapabilities() error {
	content, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return err
	}

	fields := make(map[string]string)

	for _, line := range strings.Split(string(content), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok {
			fields[key] = strings.TrimSpace(value)
		}
	}

	for _, key := range []string{
		"CapInh",
		"CapPrm",
		"CapEff",
		"CapBnd",
		"CapAmb",
	} {
		if fields[key] != "0000000000000000" {
			return fmt.Errorf(
				"unexpected %s: %q",
				key,
				fields[key],
			)
		}
	}

	if fields["NoNewPrivs"] != "1" {
		return errors.New("NoNewPrivs is not enabled")
	}

	return nil
}

func checkReadOnly(path string) error {
	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return err
	}

	if stat.Flags&unix.ST_RDONLY == 0 {
		return fmt.Errorf("mount is writable: %s", path)
	}

	return nil
}

func checkWriteDenied(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)

	if err == nil {
		_ = f.Close()

		return fmt.Errorf(
			"unexpected write access: %s",
			path,
		)
	}

	if errors.Is(err, os.ErrPermission) ||
		errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, syscall.EROFS) {
		return nil
	}

	return fmt.Errorf("unexpected error: %w", err)
}

func checkInaccessible(path string) error {
	_, err := os.Stat(path)

	if errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, os.ErrPermission) {
		return nil
	}

	if err != nil {
		return err
	}

	return fmt.Errorf("unexpected visible path: %s", path)
}

func checkNetworkInterfaces() error {
	interfaces, err := net.Interfaces()
	if err != nil {
		return err
	}

	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback == 0 {
			return fmt.Errorf(
				"unexpected network interface: %s",
				iface.Name,
			)
		}
	}

	return nil
}

func checkNetworkConnection(addr string) error {
	conn, err := net.DialTimeout(
		"tcp4",
		addr,
		time.Second,
	)

	if err != nil {
		return nil
	}

	_ = conn.Close()

	return errors.New(
		"connected to host network service",
	)
}

func checkEnvironment() error {
	allowed := map[string]bool{
		"HOME":                true,
		"TMPDIR":              true,
		"TERM":                true,
		"COLORTERM":           true,
		"LANG":                true,
		"ARCADE_CONTEXT_FILE": true,
		"ARCADE_SCORE_FILE":   true,
		"PWD":                 true,
	}

	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")

		if !allowed[key] {
			return fmt.Errorf(
				"unexpected environment variable: %s",
				key,
			)
		}
	}

	if os.Getenv("ARCADE_CONTEXT_FILE") !=
		"/workspace/context.json" {
		return errors.New("invalid context path")
	}

	if os.Getenv("ARCADE_SCORE_FILE") !=
		"/workspace/score.txt" {
		return errors.New("invalid score path")
	}

	return nil
}

func checkNestedUserNamespace() error {
	cmd := exec.Command("/game", "--child")

	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: unix.CLONE_NEWUSER,
	}

	err := cmd.Start()

	if err == nil {
		_ = cmd.Wait()

		return errors.New(
			"nested user namespace launch permitted",
		)
	}

	if errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.ENOSPC) ||
		errors.Is(err, syscall.EUSERS) {
		return nil
	}

	return fmt.Errorf("unexpected namespace error: %w", err)
}

func checkWritable(path string) error {
	const expected = "sandbox-write-test"

	if err := os.WriteFile(
		path,
		[]byte(expected),
		0600,
	); err != nil {
		return err
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	if string(content) != expected {
		return errors.New("written content mismatch")
	}

	return os.Remove(path)
}

func checkFileDescriptors() error {
	// Standard input, output and error must remain
	// connected to the game's pseudo-terminal.
	for fd := 0; fd <= 2; fd++ {
		if _, err := unix.IoctlGetTermios(
			fd,
			unix.TCGETS,
		); err != nil {
			return fmt.Errorf(
				"descriptor %d is not a terminal: %w",
				fd,
				err,
			)
		}
	}

	dir, err := os.Open("/proc/self/fd")
	if err != nil {
		return err
	}
	defer dir.Close()

	inspectionFD := int(dir.Fd())

	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err != nil {
			return err
		}

		// Ignore the expected terminal descriptors
		// and the descriptor used for this inspection.
		if fd <= 2 || fd == inspectionFD {
			continue
		}

		target, err := os.Readlink(
			"/proc/self/fd/" + entry.Name(),
		)
		if err != nil {
			return err
		}

		// Permit the Go runtime's internal polling
		// descriptors.
		switch target {
		case "anon_inode:[eventpoll]",
			"anon_inode:[eventfd]":
			continue
		}

		return fmt.Errorf(
			"unexpected open descriptor %d: %s",
			fd,
			target,
		)
	}

	return nil
}
