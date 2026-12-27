package native

// syslogPort is what is offered to listen on: 514 is where devices send, and Linux keeps it
// for whoever holds a privilege that a window does not ask for.
const syslogPort = 5514
