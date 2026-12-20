//go:build windows && (amd64 || arm64)

package userblock

// LaunchStatus is read-only. A standard user can lack permission for
// FwpmTransactionBegin0. Query individual keys with the caller's normal
// read permissions. Status, Owned and all administrative transactions
// remain separate and unchanged.
func LaunchStatus(sid string) (bool, error) {
	m, err := open(sid)
	if err != nil {
		return false, err
	}
	defer m.close()
	return checkLaunchKeys(m.inspect)
}
