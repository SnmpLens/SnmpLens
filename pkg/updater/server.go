package updater

// ServerPackage is the package of a release a server on Linux is updated with, by what
// installed it: the package manager, "" for a program that was put there by hand, which alone
// says was built to be the server and nothing else. It is "" when a release has none.
func ServerPackage(manager string, alone bool, arch string) string {
	switch {
	case manager == "" && alone && (arch == "amd64" || arch == "arm64"):
		return "SnmpLens-linux-" + arch + "-server.tar.gz"
	case arch != "amd64":
		return ""
	}
	return map[string]string{"dpkg": "SnmpLens-linux-amd64.deb", "rpm": "SnmpLens-linux-amd64.rpm", "": "SnmpLens-linux-amd64"}[manager]
}

// ServerImage is the file "docker load" reads.
func ServerImage(arch string) string { return "SnmpLens-linux-" + arch + "-server-image.tar.gz" }
