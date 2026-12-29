//go:build windows

package cli

import (
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose        = 0x00002000
	processSetQuota                     = 0x0100
	processTerminate                    = 0x0001
)

var (
	modKernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = modKernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = modKernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = modKernel32.NewProc("TerminateJobObject")
	procOpenProcess              = modKernel32.NewProc("OpenProcess")
)

type jobObjectBasicLimitInformation struct {
	perProcessUserTimeLimit int64
	perJobUserTimeLimit     int64
	limitFlags              uint32
	minimumWorkingSetSize   uintptr
	maximumWorkingSetSize   uintptr
	activeProcessLimit      uint32
	affinity                uintptr
	priorityClass           uint32
	schedulingClass         uint32
}

type ioCounters struct {
	readOperationCount  uint64
	writeOperationCount uint64
	otherOperationCount uint64
	readTransferCount   uint64
	writeTransferCount  uint64
	otherTransferCount  uint64
}

type jobObjectExtendedLimitInformationStruct struct {
	basicLimitInformation jobObjectBasicLimitInformation
	ioInfo                ioCounters
	processMemoryLimit    uintptr
	jobMemoryLimit        uintptr
	peakProcessMemoryUsed uintptr
	peakJobMemoryUsed     uintptr
}

// procHandle manages a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so the entire process tree is cleaned up on timeout.
type procHandle struct {
	job syscall.Handle
	cmd *exec.Cmd
}

func prepareCommandForTreeKill(cmd *exec.Cmd) {
	// On Windows, we assign the started process to a Job Object in attachProcessTree.
	_ = cmd
}

func attachProcessTree(cmd *exec.Cmd) *procHandle {
	h := &procHandle{cmd: cmd}
	if cmd == nil || cmd.Process == nil {
		return h
	}

	job, _, _ := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return h
	}

	var info jobObjectExtendedLimitInformationStruct
	info.basicLimitInformation.limitFlags = jobObjectLimitKillOnJobClose

	ok, _, _ := procSetInformationJobObject.Call(
		job,
		uintptr(jobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if ok == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return h
	}

	procH, _, _ := procOpenProcess.Call(
		uintptr(processSetQuota|processTerminate),
		0,
		uintptr(cmd.Process.Pid),
	)
	if procH == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return h
	}
	defer syscall.CloseHandle(syscall.Handle(procH))

	assigned, _, _ := procAssignProcessToJobObject.Call(job, procH)
	if assigned == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return h
	}

	h.job = syscall.Handle(job)
	return h
}

func (h *procHandle) killTree() {
	if h == nil {
		return
	}
	if h.job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(h.job), 1)
		_ = syscall.CloseHandle(h.job)
		h.job = 0
		return
	}
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
}

func (h *procHandle) close() {
	if h == nil {
		return
	}
	if h.job != 0 {
		_ = syscall.CloseHandle(h.job)
		h.job = 0
	}
}
