package workbench

// Independent B acceptance addendum: capture the live-link state when the
// guest has already wiped files but its success reply is lost.
// This test file adds no product behavior; it only observes the code path.
import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestJointBReplyLostKeepsLink(t *testing.T) {
	dir := t.TempDir()
	guest := &r3q1Guest{dir: filepath.Join(dir, "guest"), failStatus: http.StatusInternalServerError, failAfterWipe: true}
	r3q1WriteStore(t, dir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	beforeA, beforeB := guest.treeHash(r3q1IDA), guest.treeHash(r3q1IDB)

	s := r3q1Server(t, dir, guest)
	r3q1SeedLink(s, r3q1IDA)
	r3q1SeedLink(s, r3q1IDB)
	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))

	store := r3q1Load(t, dir)
	t.Logf("status=%d body=%s", rec.Code, rec.Body.String())
	t.Logf("A_before=%s A_after=%s A_listed=%t A_link=%t", beforeA, guest.treeHash(r3q1IDA), store.findIndex(r3q1IDA) >= 0, r3q1LinkExists(s, r3q1IDA))
	t.Logf("B_before=%s B_after=%s B_listed=%t B_link=%t", beforeB, guest.treeHash(r3q1IDB), store.findIndex(r3q1IDB) >= 0, r3q1LinkExists(s, r3q1IDB))
	if rec.Code == http.StatusOK {
		t.Fatal("reply loss reported success")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("guest A files were not wiped before reply loss")
	}
	if store.findIndex(r3q1IDA) < 0 {
		t.Fatal("host A record was removed although reply failed")
	}
	if !r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A link was stopped although guest reply failed")
	}
}
