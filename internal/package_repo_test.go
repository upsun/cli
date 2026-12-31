package internal

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Outputs captured from the package managers, for a package installed from a
// repository, installed from a downloaded file, and not installed.
const (
	aptPolicyRepo = `upsun-cli:
  Installed: 5.17.0
  Candidate: 5.17.0
  Version table:
 *** 5.17.0 500
        500 https://repositories.upsun.com/debian stable/main amd64 Packages
        100 /var/lib/dpkg/status
     5.16.0 500
        500 https://repositories.upsun.com/debian stable/main amd64 Packages
`
	aptPolicyFile = `upsun-cli:
  Installed: 5.17.0
  Candidate: 5.17.0
  Version table:
 *** 5.17.0 100
        100 /var/lib/dpkg/status
`
	aptPolicyNotInstalled = `upsun-cli:
  Installed: (none)
  Candidate: 5.17.0
  Version table:
     5.17.0 500
        500 https://repositories.upsun.com/debian stable/main amd64 Packages
`
	aptPolicyRetired = `upsun-cli:
  Installed: 5.9.0
  Candidate: 5.9.0
  Version table:
 *** 5.9.0 500
        500 https://dl.cloudsmith.io/public/platformsh/upsun-cli/deb/debian bookworm/main amd64 Packages
        100 /var/lib/dpkg/status
     5.8.0 500
        500 https://dl.cloudsmith.io/public/platformsh/upsun-cli/deb/debian bookworm/main amd64 Packages
`
	aptPolicyRetiredAndNew = `upsun-cli:
  Installed: 5.9.0
  Candidate: 5.17.0
  Version table:
     5.17.0 500
        500 https://repositories.upsun.com/debian stable/main amd64 Packages
 *** 5.9.0 500
        500 https://dl.cloudsmith.io/public/platformsh/upsun-cli/deb/debian bookworm/main amd64 Packages
        100 /var/lib/dpkg/status
`
	apkPolicyRetired = `upsun-cli policy:
  5.9.0:
    lib/apk/db/installed
    https://dl.cloudsmith.io/public/platformsh/upsun-cli/alpine/v3.21/main
`
	apkPolicyRetiredAndNew = apkPolicyRetired + `  5.17.0:
    https://repositories.upsun.com/alpine
`
	apkPolicyRepo = `upsun-cli policy:
  5.17.0:
    lib/apk/db/installed
    https://repositories.upsun.com/alpine
`
	apkPolicyFile = `upsun-cli policy:
  5.17.0:
    lib/apk/db/installed
`
	apkPolicyNotInstalled = `upsun-cli policy:
  5.17.0:
    https://repositories.upsun.com/alpine
`
	dnfRepolist = `repo id               repo name
fedora                Fedora 45 - x86_64
updates               Fedora 45 - x86_64 - Updates
upsun                 Upsun CLI
`
	dnfRepolistRetired = `repo id               repo name
fedora                Fedora 45 - x86_64
platformsh-upsun-cli  platformsh-upsun-cli
`
	yumInfoRepo = `Installed Packages
Name        : upsun-cli
Version     : 5.17.0
Repo        : installed
From repo   : upsun
`
	yumInfoFile = `Installed Packages
Name        : upsun-cli
Version     : 5.17.0
Repo        : installed
`
	yumRepolist = `repo id                        repo name                                  status
amzn2-core/2/x86_64            Amazon Linux 2 core repository             44236
upsun/x86_64                   Upsun CLI                                     26
`
)

func TestQueryRepoStatus(t *testing.T) {
	cases := []struct {
		name    string
		method  InstallMethod
		outputs map[string]string // command line -> output; other commands fail
		want    repoStatus
	}{
		{"apt repository", InstallApt, map[string]string{"apt-cache policy upsun-cli": aptPolicyRepo}, repoActive},
		{"apt retired repository", InstallApt, map[string]string{
			"apt-cache policy upsun-cli": aptPolicyRetired,
		}, repoRetired},
		{"apt retired and new repositories", InstallApt, map[string]string{
			"apt-cache policy upsun-cli": aptPolicyRetiredAndNew,
		}, repoActive},
		{"apt file", InstallApt, map[string]string{"apt-cache policy upsun-cli": aptPolicyFile}, repoNone},
		{"apt not installed", InstallApt, map[string]string{"apt-cache policy upsun-cli": aptPolicyNotInstalled}, repoNone},
		{"apt query fails", InstallApt, nil, repoNone},
		{"apk repository", InstallApk, map[string]string{"apk --no-network policy upsun-cli": apkPolicyRepo}, repoActive},
		{"apk retired repository", InstallApk, map[string]string{
			"apk --no-network policy upsun-cli": apkPolicyRetired,
		}, repoRetired},
		{"apk retired and new repositories", InstallApk, map[string]string{
			"apk --no-network policy upsun-cli": apkPolicyRetiredAndNew,
		}, repoActive},
		{"apk file", InstallApk, map[string]string{"apk --no-network policy upsun-cli": apkPolicyFile}, repoNone},
		{"apk not installed", InstallApk, map[string]string{
			"apk --no-network policy upsun-cli": apkPolicyNotInstalled,
		}, repoNone},
		{"dnf repository", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "upsun\n\n",
			"dnf -C -q repolist --enabled":                                  dnfRepolist,
		}, repoActive},
		{"dnf repository disabled", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "upsun\n",
			"dnf -C -q repolist --enabled":                                  strings.ReplaceAll(dnfRepolist, "upsun ", "other "),
		}, repoNone},
		{"dnf retired repository", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "platformsh-upsun-cli\n",
			"dnf -C -q repolist --enabled":                                  dnfRepolistRetired,
		}, repoRetired},
		{"dnf retired and new repositories", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "platformsh-upsun-cli\n",
			"dnf -C -q repolist --enabled":                                  dnfRepolistRetired + "upsun  Upsun CLI\n",
		}, repoActive},
		{"dnf retired repository replaced", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "platformsh-upsun-cli\n",
			"dnf -C -q repolist --enabled":                                  dnfRepolist,
		}, repoActive},
		{"dnf retired repository removed", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "platformsh-upsun-cli\n",
			"dnf -C -q repolist --enabled":                                  "repo id   repo name\n",
		}, repoNone},
		{"dnf command line", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "@commandline\n",
			"dnf -C -q repolist --enabled":                                  dnfRepolist,
		}, repoNone},
		{"dnf unknown", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "<unknown>\n",
			"dnf -C -q repolist --enabled":                                  dnfRepolist,
		}, repoNone},
		{"dnf4 rpm -i", InstallDnf, map[string]string{
			"dnf -C -q repoquery --installed --qf %{from_repo}\n upsun-cli": "\n\n",
			"dnf -C -q repolist --enabled":                                  "repo id   repo name\n",
		}, repoNone},
		{"yum repository", InstallYum, map[string]string{
			"yum -C -q info installed upsun-cli": yumInfoRepo,
			"yum -C -q repolist enabled":         yumRepolist,
		}, repoActive},
		{"yum retired repository", InstallYum, map[string]string{
			"yum -C -q info installed upsun-cli": strings.ReplaceAll(yumInfoRepo, ": upsun\n", ": platformsh-cli\n"),
			"yum -C -q repolist enabled":         strings.ReplaceAll(yumRepolist, "upsun/", "platformsh-cli/"),
		}, repoRetired},
		{"yum file", InstallYum, map[string]string{
			"yum -C -q info installed upsun-cli": yumInfoFile,
			"yum -C -q repolist enabled":         yumRepolist,
		}, repoNone},
		{"yum repolist fails", InstallYum, map[string]string{
			"yum -C -q info installed upsun-cli": yumInfoRepo,
		}, repoNone},
		{"unknown method", InstallPackage, nil, repoNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			output := func(name string, args ...string) (string, error) {
				if out, ok := c.outputs[name+" "+strings.Join(args, " ")]; ok {
					return out, nil
				}
				return "", errors.New("exit status 1")
			}
			assert.Equal(t, c.want, queryRepoStatus(c.method, "upsun-cli", output))
		})
	}
}

func TestRepoEnabled(t *testing.T) {
	assert.True(t, repoEnabled("upsun", dnfRepolist))
	assert.True(t, repoEnabled("upsun", yumRepolist))
	assert.True(t, repoEnabled("amzn2-core", yumRepolist))
	assert.True(t, repoEnabled("upsun", "!upsun/x86_64   Upsun CLI   26\n"))
	assert.False(t, repoEnabled("repo", dnfRepolist))
	assert.False(t, repoEnabled("", dnfRepolist))
	assert.False(t, repoEnabled("other", dnfRepolist))
}

func TestAptRepoStatus(t *testing.T) {
	assert.Equal(t, repoActive, aptRepoStatus(aptPolicyRepo))
	assert.Equal(t, repoNone, aptRepoStatus(aptPolicyFile))
	assert.Equal(t, repoNone, aptRepoStatus(""))
	// A version that is a number, without a repository.
	assert.Equal(t, repoNone, aptRepoStatus(
		"x:\n  Version table:\n *** 1 100\n        100 /var/lib/dpkg/status\n     2 500\n"))
}
