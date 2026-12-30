package truths

import "testing"

func TestScheduledPollAutoCompleteDiscoveryIdentity(t *testing.T) {
	truth := ScheduledPollAutoCompleteDiscovery{
		TimerName: "autocomplete.group.group-a", GroupID: "group-a", ObservedOn: "2026-09-01", Timezone: "Europe/London",
	}
	if got, want := truth.Identity(), "autocomplete.group.group-a_group-a_2026-09-01_Europe/London"; got != want {
		t.Fatalf("Identity() = %q, want %q", got, want)
	}

	otherGroup := ScheduledPollAutoCompleteDiscovery{
		TimerName: "autocomplete.group.group-b", GroupID: "group-b", ObservedOn: "2026-09-01", Timezone: "Europe/London",
	}
	if got := truth.Identity(); got == otherGroup.Identity() {
		t.Fatalf("different Group identities collided: %q", got)
	}
}

func TestPollAutoCompletionDueIdentity(t *testing.T) {
	truth := PollAutoCompletionDue{Poll: PollAutoCompletionSnapshot{
		GroupID: "group-a", PollID: "poll-1", PollDate: "2026-09-01",
	}}
	if got, want := truth.Identity(), "group-a_poll-1_2026-09-01"; got != want {
		t.Fatalf("Identity() = %q, want %q", got, want)
	}
}
