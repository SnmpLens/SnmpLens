//go:build !linux

package native

// syslogPort is what is offered to listen on: where devices send unless they are told.
const syslogPort = 514
