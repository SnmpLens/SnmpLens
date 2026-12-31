package maintenance

import "syscall/js"

func localNames() []string {
	intl := js.Global().Get("Intl")
	if !intl.Truthy() {
		return nil
	}
	return []string{intl.Get("DateTimeFormat").New().Call("resolvedOptions").Get("timeZone").String()}
}
