package conversation

import (
	"errors"
	"sync"
	"testing"

	"github.com/abhinavxd/libredesk/internal/envelope"
)

func TestConcurrentAssigneeEditsRejectStaleSelection(t *testing.T) {
	for _, customer := range []bool{false, true} {
		name := "assignment_conflict_public"
		if customer {
			name = "assignment_conflict_customer"
		}
		t.Run(name, func(t *testing.T) {
			m := routingFixture(t, name)
			uuid := routingTicket(t, m, "Open", customer)
			actor, err := m.userStore.GetAgent(103, "")
			if err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			results := make(chan error, 2)
			for _, id := range []int{101, 102} {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					results <- m.SetConversationUserAssignees(uuid, []int{id}, actor, []int{})
				}(id)
			}
			wg.Wait()
			close(results)
			success, conflicts := 0, 0
			for err := range results {
				if err == nil {
					success++
					continue
				}
				var e envelope.Error
				if errors.As(err, &e) && e.ErrorType == envelope.ConflictError {
					conflicts++
				} else {
					t.Fatal(err)
				}
			}
			if success != 1 || conflicts != 1 {
				t.Fatalf("success=%d conflicts=%d", success, conflicts)
			}
			current, err := m.GetConversation(0, uuid, "")
			if err != nil {
				t.Fatal(err)
			}
			first := int(current.AssignedUserIDs[0])
			second := 101
			if first == 101 {
				second = 102
			}
			if err := m.SetConversationUserAssignees(uuid, []int{first, second}, actor, []int{first}); err != nil {
				t.Fatal(err)
			}
			current, err = m.GetConversation(0, uuid, "")
			if err != nil || len(current.AssignedUserIDs) != 2 {
				t.Fatalf("multi assignment lost: %v %v", current.AssignedUserIDs, err)
			}
			var jobs int
			if err := m.db.Get(&jobs, `SELECT count(*) FROM assignment_notification_jobs WHERE conversation_id=$1 AND source_type='user'`, current.ID); err != nil || jobs != 2 {
				t.Fatalf("jobs %d %v", jobs, err)
			}
		})
	}
}

func TestAutomaticClaimKeepsCanonicalMultiAssignment(t *testing.T) {
	m := routingFixture(t, "assignment_claim_canonical")
	var uuid string
	if err := m.db.Get(&uuid, `INSERT INTO conversations(contact_id,inbox_id,status_id,assigned_team_id) VALUES(105,102,101,202) RETURNING uuid`); err != nil {
		t.Fatal(err)
	}
	actor, err := m.userStore.GetAgent(103, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.ClaimUnassignedConversation(uuid, 101, 202, actor); err != nil {
		t.Fatal(err)
	}
	if err = m.SetConversationUserAssignees(uuid, []int{101, 102}, actor, []int{101}); err != nil {
		t.Fatal(err)
	}
	current, err := m.GetConversation(0, uuid, "")
	if err != nil || len(current.AssignedUserIDs) != 2 {
		t.Fatalf("claim overwritten: %v %v", current.AssignedUserIDs, err)
	}
	if err = m.ClaimUnassignedConversation(uuid, 104, 202, actor); !errors.Is(err, ErrConversationAlreadyAssigned) {
		t.Fatalf("claimed assigned ticket: %v", err)
	}
}
