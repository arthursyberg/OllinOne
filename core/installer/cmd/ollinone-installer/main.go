// Command ollinone-installer runs on the OllinOne thumbstick and turns the
// machine it booted into an OllinOne Core.
//
// It asks its questions on the terminal, unless it finds an answer file: one
// given with -answers, or one passed by QEMU as the firmware config item
// opt/ollinone/answers (used by the end-to-end test).
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/arthursyberg/OllinOne/core/installer"
)

const (
	fwCfgAnswers = "/sys/firmware/qemu_fw_cfg/by_name/opt/ollinone/answers/raw"
	logPath      = "/run/ollinone-install.log"
)

func main() {
	answersPath := flag.String("answers", "", "install unattended from this answer file")
	flag.Parse()

	console := installer.TerminalConsole(os.Stdin)
	for {
		unattended, err := install(console, *answersPath)
		if err == nil {
			return
		}
		console.Printf("\nThe installation did not finish: %s\n", err)
		if errors.Is(err, installer.ErrCancelled) {
			console.Printf("Nothing has been changed.\n")
		} else {
			console.Printf("The details are in %s (open a shell on the second screen with Ctrl+Alt+F2).\n", logPath)
		}
		if unattended {
			// The test harness watches the serial port for this line.
			if log, err := os.ReadFile(logPath); err == nil {
				lines := strings.Split(string(log), "\n")
				fmt.Fprintf(serial(), "--- end of %s\n%s\n---\n", logPath, strings.Join(lines[max(0, len(lines)-60):], "\n"))
			}
			fmt.Fprintf(serial(), "OLLINONE-INSTALL-FAILED: %s\n", err)
			exec.Command("systemctl", "poweroff").Run()
			return
		}
		console.Printf("Press Enter to start again.")
		fmt.Scanln()
	}
}

func install(console *installer.Console, answersPath string) (unattended bool, err error) {
	m, err := installer.Probe()
	if err != nil {
		return false, err
	}
	var a installer.Answers
	if answers := findAnswerFile(answersPath); answers != "" {
		unattended = true
		f, err := os.Open(answers)
		if err != nil {
			return true, err
		}
		a, err = installer.ParseAnswerFile(f, m)
		f.Close()
		if err != nil {
			return true, err
		}
		console.Printf("Installing unattended from %s.\n", answers)
	} else if a, err = installer.Ask(console, m); err != nil {
		return false, err
	}

	out := io.Writer(os.Stdout)
	if a.SerialLog {
		out = io.MultiWriter(os.Stdout, serial())
	}
	log, err := os.Create(logPath)
	if err != nil {
		return unattended, err
	}
	defer log.Close()
	in := &installer.Installer{
		Answers: a,
		Machine: m,
		Say:     func(format string, args ...any) { fmt.Fprintf(out, format, args...) },
		Log:     log,
	}
	fmt.Fprintf(out, "\nInstalling OllinOne. Do not turn the machine off.\n\n")
	res, err := in.Run()
	if err != nil {
		return unattended, err
	}
	// The marker goes out before the closing screen: the serial console
	// is slow, and output still queued when the machine powers off is lost.
	fmt.Fprintf(serial(), "OLLINONE-INSTALL-OK %s\n", res.URL)
	done(out, a, res)

	if unattended {
		exec.Command("systemctl", string(a.Finish)).Run()
		return true, nil
	}
	console.Printf("\nRemove the thumbstick, then press Enter to restart into OllinOne.")
	fmt.Scanln()
	restart()
	return false, nil
}

// restart restarts the machine once the thumbstick is out. systemctl lives
// on the stick's live system, which is gone by then unless still cached,
// so when it cannot run, the kernel restarts the machine directly: the
// installed system is already written and unmounted.
func restart() {
	if exec.Command("systemctl", "reboot").Run() == nil {
		return
	}
	syscall.Sync()
	syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART)
}

func done(out io.Writer, a installer.Answers, res installer.Result) {
	fmt.Fprintf(out, "\nOllinOne is installed.\n\n")
	// The guide is served over plain HTTP, so a device can trust the Hub's
	// certificate authority before its first HTTPS visit warns about it.
	guide := "http://" + res.Address + "/trust"
	fmt.Fprintf(out, "After the restart, the Hub is at:\n\n")
	fmt.Fprintf(out, "    %s\n    https://%s.local\n\n", res.URL, a.Hostname)
	fmt.Fprintf(out, "On each phone or laptop, first open this page (or scan the code). It sets the\n")
	fmt.Fprintf(out, "device up to trust the Hub, so browsers show no warning, then takes you to it:\n\n")
	fmt.Fprintf(out, "    %s\n\n", guide)
	if qr, err := installer.QRText(guide); err == nil {
		fmt.Fprint(out, indent(qr, "    "))
	}
	fmt.Fprintf(out, "\nThe Hub's first-run setup will give you a Recovery Kit holding the disk's\n")
	fmt.Fprintf(out, "recovery key. Keep it somewhere safe, outside this machine.\n")
}

func findAnswerFile(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	exec.Command("modprobe", "qemu_fw_cfg").Run()
	if _, err := os.Stat(fwCfgAnswers); err == nil {
		return fwCfgAnswers
	}
	return ""
}

// serial is the first serial port, or io.Discard when there is none.
func serial() io.Writer {
	f, err := os.OpenFile("/dev/ttyS0", os.O_WRONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		return io.Discard
	}
	return f
}

func indent(s, prefix string) string {
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "")
}
