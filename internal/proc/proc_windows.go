//go:build windows

package proc

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	jobsMu sync.Mutex
	jobs   = map[*exec.Cmd]windows.Handle{}
)

// ConfigureGroup configures child process termination on Windows using a new
// process group and process-tree / Job Object termination on cancellation.
func ConfigureGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
	cmd.Cancel = func() error {
		return KillGroup(cmd)
	}
}

// AttachGroup binds a started child process to a Windows Job Object configured
// with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so descendants are terminated when
// the job is killed or if the parent exits unexpectedly.
func AttachGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	defer func() { _ = windows.CloseHandle(procHandle) }()
	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	jobsMu.Lock()
	if old, ok := jobs[cmd]; ok {
		_ = windows.CloseHandle(old)
	}
	jobs[cmd] = job
	jobsMu.Unlock()
	return nil
}

// ReleaseGroup closes and removes any Job Object associated with cmd after the
// process has exited.
func ReleaseGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	jobsMu.Lock()
	job, ok := jobs[cmd]
	if ok {
		delete(jobs, cmd)
	}
	jobsMu.Unlock()
	if ok {
		_ = windows.CloseHandle(job)
	}
}

// KillGroup terminates the process and all descendants via its Job Object when
// attached, falling back to a Toolhelp32 process-tree walk otherwise.
func KillGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	jobsMu.Lock()
	job, ok := jobs[cmd]
	if ok {
		delete(jobs, cmd)
	}
	jobsMu.Unlock()
	if ok {
		termErr := windows.TerminateJobObject(job, 1)
		closeErr := windows.CloseHandle(job)
		return errors.Join(termErr, closeErr)
	}
	return terminateProcessTree(uint32(cmd.Process.Pid))
}

func terminateProcessTree(rootPID uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return terminateSingle(rootPID)
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	children := map[uint32][]uint32{}
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
	}

	// Collect breadth-first, then terminate leaves before parents.
	order := []uint32{rootPID}
	seen := map[uint32]bool{rootPID: true}
	for i := 0; i < len(order); i++ {
		for _, child := range children[order[i]] {
			if !seen[child] {
				seen[child] = true
				order = append(order, child)
			}
		}
	}
	var errs []error
	for i := len(order) - 1; i >= 0; i-- {
		if err := terminateSingle(order[i]); err != nil && !errors.Is(err, windows.ERROR_INVALID_PARAMETER) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func terminateSingle(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return windows.TerminateProcess(h, 1)
}
