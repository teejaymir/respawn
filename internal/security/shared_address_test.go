package security

import (
	"net/netip"
	"testing"
)

// TestJudgeAddressUsage checks from how many logins on an address counts as shared, and which cause every kind of address has.
func TestJudgeAddressUsage(t *testing.T) {
	check := SharedAddressCheck{OwnAddresses: []netip.Addr{netip.MustParseAddr("10.89.0.3"), netip.MustParseAddr("fd00::3")}}
	const other = "198.51.100.9"
	for _, testCase := range []struct {
		usage []addressUsage
		want  SharedAddress
	}{
		// How many
		{nil, SharedAddress{}},
		{[]addressUsage{{"192.168.5.1", 9}}, SharedAddress{}},
		{[]addressUsage{{"192.168.5.1", 10}}, SharedAddress{"192.168.5.1", CauseInternal}},
		{[]addressUsage{{"192.168.5.1", 9}, {other, 1}}, SharedAddress{"192.168.5.1", CauseInternal}},
		{[]addressUsage{{"192.168.5.1", 9}, {other, 2}}, SharedAddress{}},
		{[]addressUsage{{"192.168.5.1", 18}, {other, 1}, {"198.51.100.10", 1}}, SharedAddress{"192.168.5.1", CauseInternal}},
		{[]addressUsage{{"192.168.5.1", 17}, {other, 3}}, SharedAddress{}},
		// Which cause
		{[]addressUsage{{"10.89.0.3", 20}}, SharedAddress{"10.89.0.3", CausePortForwarding}},
		{[]addressUsage{{"::ffff:10.89.0.3", 20}}, SharedAddress{"10.89.0.3", CausePortForwarding}},
		{[]addressUsage{{"fd00::3", 20}}, SharedAddress{"fd00::3", CausePortForwarding}},
		{[]addressUsage{{"10.89.0.1", 20}}, SharedAddress{"10.89.0.1", CauseInternal}},
		{[]addressUsage{{"127.0.0.1", 20}}, SharedAddress{"127.0.0.1", CauseInternal}},
		{[]addressUsage{{"::1", 20}}, SharedAddress{"::1", CauseInternal}},
		{[]addressUsage{{"fe80::1%eth0", 20}}, SharedAddress{"fe80::1", CauseInternal}},
		{[]addressUsage{{"100.64.0.7", 20}}, SharedAddress{"100.64.0.7", CauseInternal}},
		{[]addressUsage{{"203.0.113.7", 20}}, SharedAddress{"203.0.113.7", CausePublic}},
		{[]addressUsage{{"2001:db8::7", 20}}, SharedAddress{"2001:db8::7", CausePublic}},
		{[]addressUsage{{"@", 20}}, SharedAddress{}},
	} {
		if got := judgeAddressUsage(testCase.usage, check); got != testCase.want {
			t.Errorf("%+v: got %+v, want %+v", testCase.usage, got, testCase.want)
		}
	}
}

// TestJudgeTrustedAddresses checks when logins from trusted addresses count as a wrong setup: much sooner than a shared address, all
// trusted addresses together, and before every other cause.
func TestJudgeTrustedAddresses(t *testing.T) {
	check := SharedAddressCheck{
		OwnAddresses: []netip.Addr{netip.MustParseAddr("10.89.0.3")},
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.89.0.3/32"), netip.MustParsePrefix("192.168.0.0/16"),
			netip.MustParsePrefix("203.0.113.7/32"), netip.MustParsePrefix("fe80::/64")},
	}
	const other = "198.51.100.9"
	for _, testCase := range []struct {
		name  string
		usage []addressUsage
		want  SharedAddress
	}{
		{"two accounts", []addressUsage{{"192.168.5.1", 2}}, SharedAddress{}},
		{"three accounts", []addressUsage{{"192.168.5.1", 3}}, SharedAddress{"192.168.5.1", CauseTrustedProxy}},
		{"a minority of the logins", []addressUsage{{other, 17}, {"192.168.5.1", 3}}, SharedAddress{"192.168.5.1", CauseTrustedProxy}},
		{"too few, next to many others", []addressUsage{{other, 18}, {"192.168.5.1", 2}}, SharedAddress{other, CausePublic}},
		{"every guest with an own address of a trusted network", []addressUsage{{"192.168.5.1", 1}, {"192.168.5.2", 1}, {"192.168.5.3", 1}},
			SharedAddress{"192.168.5.1", CauseTrustedProxy}},
		{"two of them", []addressUsage{{"192.168.5.1", 1}, {"192.168.5.2", 1}, {other, 1}}, SharedAddress{}},
		{"the most frequent one is named", []addressUsage{{other, 6}, {"192.168.5.7", 2}, {"192.168.5.1", 1}},
			SharedAddress{"192.168.5.7", CauseTrustedProxy}},
		{"before the own address", []addressUsage{{"10.89.0.3", 20}}, SharedAddress{"10.89.0.3", CauseTrustedProxy}},
		{"before a public address", []addressUsage{{"203.0.113.7", 20}}, SharedAddress{"203.0.113.7", CauseTrustedProxy}},
		{"IPv4 written as IPv6", []addressUsage{{"::ffff:192.168.5.1", 3}}, SharedAddress{"192.168.5.1", CauseTrustedProxy}},
		// clientip does not trust an address with a zone either, so its header was not read
		{"address with a zone", []addressUsage{{"fe80::1%eth0", 9}}, SharedAddress{}},
		{"unreadable address in front", []addressUsage{{"@", 5}, {"192.168.5.1", 3}}, SharedAddress{"192.168.5.1", CauseTrustedProxy}},
	} {
		if got := judgeAddressUsage(testCase.usage, check); got != testCase.want {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// TestSharedAddressNeedsAction checks which causes the card on Admin → Übersicht warns of.
func TestSharedAddressNeedsAction(t *testing.T) {
	for shared, want := range map[SharedAddress]bool{
		{}:                                 false,
		{"10.89.0.3", CausePortForwarding}: true,
		{"192.168.5.1", CauseInternal}:     true,
		{"203.0.113.7", CausePublic}:       false,
		{"203.0.113.7", CauseTrustedProxy}: true,
	} {
		if got := shared.NeedsAction(); got != want {
			t.Errorf("%+v needs action: %v, want %v", shared, got, want)
		}
	}
}

// TestSharedAddressWithoutCheck checks that the development system, where the check is never switched on, does not even ask the database.
func TestSharedAddressWithoutCheck(t *testing.T) {
	if shared, err := (&Service{}).SharedAddress(t.Context()); err != nil || shared.IsFound() {
		t.Errorf("got %+v, %v, want nothing", shared, err)
	}
}
