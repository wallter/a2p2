//go:build bench

package core

func ForgetVerified() {
	verifyMemo.mu.Lock()
	defer verifyMemo.mu.Unlock()
	verifyMemo.cur, verifyMemo.prev = nil, nil
}
