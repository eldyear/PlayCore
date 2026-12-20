package main

import (
	"log"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startChild: сторожа убили — рабочий процесс не должен остаться держать порт. Windows сама завершает
// процессы задания (job), когда закрывается его последний дескриптор, то есть вместе со сторожем.
func startChild(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := joinJob(uint32(cmd.Process.Pid)); err != nil {
		log.Printf("сторож: рабочий процесс не привязан: %v", err)
	}
	return nil
}

var childJob windows.Handle

func joinJob(pid uint32) error {
	if childJob == 0 {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return err
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			windows.CloseHandle(job)
			return err
		}
		childJob = job
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(p)
	return windows.AssignProcessToJobObject(childJob, p)
}
