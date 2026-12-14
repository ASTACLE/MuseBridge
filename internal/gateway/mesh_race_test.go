package gateway

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/token"
)

// Mesh job race regression (second review): meshCreate copied
// the job after unlocking the store (racing a claim/result
// mutation), and every handed-out copy shared the ApprovalExp
// pointer with the stored job. Run with -race.
func TestMeshJobConcurrentCreateClaimResult(t *testing.T) {
	s, aID, _, bID, _ := meshServer(t)
	if err := s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true}); err != nil {
		t.Fatal(err)
	}
	aTok, err := s.tokens.Get(aID)
	if err != nil {
		t.Fatal(err)
	}
	bTok, err := s.tokens.Get(bID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, status, msg := s.meshCreate(aTok, bTok, &meshJob{Kind: meshKindTask, Title: "任务", Body: "内容"})
			if msg != "" {
				t.Errorf("meshCreate: %d %s", status, msg)
				return
			}
			// Mutating the returned copy must not touch the store.
			job.Status = "mutated"
			exp := time.Now()
			job.ApprovalExp = &exp
			for j := 0; j < 20; j++ {
				if got, ok := s.meshGet(job.ID); ok {
					_, _ = json.Marshal(got)
					if got.Status == "mutated" {
						t.Errorf("returned job aliased stored job")
						return
					}
				}
				_, _ = json.Marshal(s.meshList())
			}
		}()
	}
	wg.Wait()
}

// cloneMeshJob deep-copies ApprovalExp.
func TestCloneMeshJobIsolation(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	j := &meshJob{ID: "mesh_1", Status: meshPendingApproval, ApprovalExp: &exp}
	cp := cloneMeshJob(j)
	*cp.ApprovalExp = time.Time{}
	cp.Status = meshDone
	if j.ApprovalExp.IsZero() || j.Status != meshPendingApproval {
		t.Fatalf("clone aliased stored job: %+v", j)
	}
}
