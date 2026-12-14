package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
	"github.com/cornyk/beanstalkd-manager/internal/tunnel"
)

// translated is an error with a user-facing message that still wraps the
// original error (for errors.Is / errors.As).
type translated struct {
	msg string
	err error
}

func (t translated) Error() string { return t.msg }
func (t translated) Unwrap() error { return t.err }

// tr returns the translated message key (formatted with args) wrapping err.
func tr(err error, key string, args ...any) error {
	return translated{msg: i18n.T(key, args...), err: err}
}

// dialError explains why a direct connection to addr failed.
func dialError(addr string, err error) error {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &dns):
		return tr(err, "net.dns", dns.Name)
	case errors.Is(err, syscall.ECONNREFUSED):
		return tr(err, "net.refused", addr)
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return tr(err, "net.timeout", addr)
	}
	return tr(err, "net.other", addr, err)
}

// tunnelError explains why a connection through jump host jump to target
// failed: at the jump host, at login, or between the jump host and target.
func tunnelError(jump, target, mode, keyFile string, err error) error {
	var hke *tunnel.HostKeyError
	var oce *ssh.OpenChannelError
	switch {
	case errors.As(err, &hke):
		if hke.Changed {
			return tr(err, "ssh.changed", hke.Host, hke.KeyType, hke.Fingerprint)
		}
		return tr(err, "ssh.unknownkey", hke.Host)
	case errors.Is(err, tunnel.ErrNoAgentKeys):
		return tr(err, "ssh.noagent")
	case errors.Is(err, tunnel.ErrNoAuth):
		return tr(err, "ssh.noauth")
	case errors.Is(err, tunnel.ErrNeedsPassphrase):
		return tr(err, "ssh.passphrase")
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission):
		return tr(err, "ssh.keyfile", keyFile, err)
	case strings.Contains(err.Error(), "unable to authenticate"):
		return tr(err, "ssh.auth."+mode, jump)
	case errors.As(err, &oce):
		return tr(err, "ssh.target", target, oce.Message)
	case strings.Contains(err.Error(), "ssh: handshake failed") &&
		(errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)):
		return tr(err, "ssh.closed", jump)
	case strings.Contains(err.Error(), "ssh: handshake failed"):
		return tr(err, "ssh.jump", jump, err)
	case errors.Is(err, context.Canceled):
		return err
	}
	return tr(err, "ssh.jump", jump, err)
}

// asHostKey returns the host key error inside err, if any.
func asHostKey(err error) *tunnel.HostKeyError {
	var hke *tunnel.HostKeyError
	if errors.As(err, &hke) {
		return hke
	}
	return nil
}

// friendly turns protocol and network errors into messages for the user.
// Errors about a specific job should go through jobError first.
func friendly(err error) error {
	if err == nil || errors.As(err, new(translated)) {
		return err
	}
	var se *beanstalk.ServerError
	switch {
	case errors.As(err, &se) && se.Cmd == "reserve-job" && se.Reply == "UNKNOWN_COMMAND":
		return tr(err, "bs.needs112")
	case errors.As(err, &se):
		return tr(err, "bs.server", se.Reply)
	case errors.Is(err, beanstalk.ErrBadTube):
		name := err.Error()
		if i := strings.Index(name, ": "); i >= 0 {
			name = strings.Trim(name[i+2:], `"`)
		}
		return tr(err, "bs.badtube", name)
	case errors.Is(err, beanstalk.ErrJobTooBig):
		return tr(err, "bs.toobig")
	case errors.Is(err, beanstalk.ErrDraining):
		return tr(err, "bs.draining")
	case errors.Is(err, beanstalk.ErrTimedOut):
		return tr(err, "bs.timedout")
	case errors.Is(err, beanstalk.ErrDeadlineSoon):
		return tr(err, "bs.deadline")
	case errors.Is(err, beanstalk.ErrNotIgnored):
		return tr(err, "bs.lastwatch")
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return tr(err, "net.lost", err)
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return tr(err, "net.lost", err)
	}
	return err
}

// jobError explains errors about job id.
func jobError(id uint64, err error) error {
	switch {
	case errors.Is(err, beanstalk.ErrNotFound):
		return tr(err, "bs.notfound", id)
	case errors.Is(err, beanstalk.ErrReserved):
		return tr(err, "bs.reserved", id)
	}
	return friendly(err)
}
