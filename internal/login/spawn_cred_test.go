package login

import (
	"os/user"
	"strconv"
	"testing"
)

// resolveCredential takes the primary gid + supplementary groups from the user
// database, never from the Identity.
func TestResolveCredentialUsesUserDatabase(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skipf("no current user in passwd: %v", err)
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	gid, _ := strconv.ParseUint(u.Gid, 10, 32)

	cred, err := resolveCredential(Identity{UID: uint32(uid), GID: 12345, Name: u.Username}, 0, false)
	if err != nil {
		t.Fatalf("resolveCredential: %v", err)
	}
	if cred.Uid != uint32(uid) || cred.Gid != uint32(gid) {
		t.Errorf("cred uid/gid = %d/%d, want %d/%d (from passwd, not the Identity)", cred.Uid, cred.Gid, uid, gid)
	}
	want, err := u.GroupIds()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{u.Gid: true}
	for _, group := range cred.Groups {
		got[strconv.FormatUint(uint64(group), 10)] = true
	}
	for _, group := range want {
		if !got[group] {
			t.Errorf("missing group %s", group)
		}
	}
}

// A name that resolves to a different uid than the session's is refused rather
// than spawning with someone else's groups.
func TestResolveCredentialRejectsUIDMismatch(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skipf("no current user in passwd: %v", err)
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	if _, err := resolveCredential(Identity{UID: uint32(uid) + 1, Name: u.Username}, 0, false); err == nil {
		t.Error("uid mismatch: want error, got nil")
	}
	if _, err := resolveCredential(Identity{UID: uint32(uid), Name: "no-such-user-wash"}, 0, false); err == nil {
		t.Error("unknown user: want error, got nil")
	}
}

func TestSupplementaryGroupsDedupes(t *testing.T) {
	got, err := supplementaryGroups(1000, []string{"1000", "996", "996", "104"}, 104, true)
	if err != nil || len(got) != 2 || got[0] != 996 || got[1] != 104 {
		t.Fatalf("groups = %v, err = %v", got, err)
	}
}
