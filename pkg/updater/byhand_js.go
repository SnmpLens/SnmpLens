package updater

import "errors"

// byHand has nothing to install in a page: see target.
func byHand(string) (string, error) { return "", errors.New("a browser has no package to install") }

// Downloads is where a page's files are given to the browser.
func Downloads() string { return "/tmp/Downloads" }
