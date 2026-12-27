//go:build atol_native

package relay

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"
)

type usbProcess struct {
	ctx    context.Context
	child  *exec.Cmd
	input  io.WriteCloser
	output *json.Decoder
}

func (p *usbProcess) open() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	child := exec.CommandContext(p.ctx, exe, "--atol-usb")
	in, err := child.StdinPipe()
	if err != nil {
		return false
	}
	out, err := child.StdoutPipe()
	if err != nil {
		in.Close()
		return false
	}
	if child.Start() != nil {
		in.Close()
		out.Close()
		return false
	}
	p.child, p.input, p.output = child, in, json.NewDecoder(io.LimitReader(out, maxExchange))
	return true
}

func (p *usbProcess) close() {
	if p.child != nil {
		p.input.Close()
		p.child.Wait()
		p.child = nil
	}
}

func (p *usbProcess) invoke(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
	if p.child == nil && !p.open() {
		return nativeAnswer{Error: "worker_start"}
	}
	pid := p.child.Process.Pid
	if p.ctx.Err() == nil && json.NewEncoder(p.input).Encode(j) == nil {
		for {
			var a nativeAnswer
			if p.output.Decode(&a) != nil || a.PID != pid {
				break
			}
			if a.Event == "answer" {
				// The driver host exits on every error. Reap it before opening
				// a fresh instance, including when USB is still absent.
				if a.Error != "" {
					p.close()
				}
				return a
			}
			if record == nil || a.Event != "calling" && a.Event != "returned" || !record(a) {
				break
			}
		}
	}
	child := p.child
	p.close()
	return nativeAnswer{PID: pid, WorkerExit: child.ProcessState.ExitCode(), Error: "disconnected"}
}

func RunNative(ctx context.Context, file *os.File, conn Connection, roots *x509.CertPool, trial, mode string) {
	s := nativeSupervisor(file, trial, mode, conn.Serial)
	if s == nil || roots == nil {
		return
	}
	child := usbProcess{ctx: ctx}
	defer child.close()
	s.invoke = child.invoke
	s.run(ctx, conn, roots)
}

// One ATOL instance on one OS thread for the entire child lifetime.
// Only the disposable lab ticket selects a failure point or a sale timeout.
func NativeChild(filePath, trial, mode, serial, tag string, expires int64) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	target := nativeTarget{serial, tag}
	in := json.NewDecoder(io.LimitReader(os.Stdin, maxExchange))
	out := json.NewEncoder(os.Stdout)
	send := func(a nativeAnswer) bool { a.PID = os.Getpid(); return out.Encode(a) == nil }
	d, why := openUSB()
	if why != "" {
		send(nativeAnswer{Event: "answer", Error: why})
		return
	}
	defer d.close()
	for {
		var j nativeJob
		if in.Decode(&j) != nil {
			return
		}
		if time.Now().Unix() >= expires || !authorizedJob(filePath, trial, mode, j) {
			send(nativeAnswer{Event: "answer", Error: "unreserved"})
			return
		}
		var timer *time.Timer
		a := target.handle(d, j, func(event string) {
			if event == "calling" && time.Now().Unix() >= expires {
				os.Exit(90)
			}
			if timer != nil {
				timer.Stop()
			}
			if !send(nativeAnswer{Event: event}) && event == "calling" {
				os.Exit(91)
			}
			if j.Index != 1 {
				return
			}
			if mode == "after" && event == "returned" {
				os.Exit(87)
			}
			if event == "calling" {
				timer = j.saleTimer(mode, os.Exit)
			}
		})
		if timer != nil {
			timer.Stop()
		}
		a.Event = "answer"
		if !send(a) || a.Error != "" {
			return
		}
	}
}
