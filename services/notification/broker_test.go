package notification

import (
	"testing"
	"time"
)

func TestBroker_PublishWakesEverySubscriberOfTheSameRecipient(t *testing.T) {
	// Arrange
	b := NewBroker()
	wakeA, unsubA := b.Subscribe("user-1")
	defer unsubA()
	wakeB, unsubB := b.Subscribe("user-1")
	defer unsubB()

	// Act
	b.Publish("user-1")

	// Assert
	assertWoken(t, wakeA)
	assertWoken(t, wakeB)
}

func TestBroker_PublishDoesNotWakeADifferentRecipient(t *testing.T) {
	// Arrange
	b := NewBroker()
	wake, unsub := b.Subscribe("user-1")
	defer unsub()

	// Act
	b.Publish("user-2")

	// Assert
	assertNotWoken(t, wake)
}

func TestBroker_PublishGlobalRecipientWakesEverySubscriberRegardlessOfTheirOwnRecipient(t *testing.T) {
	// Arrange: GLOBAL-scope events are visible to every recipient
	// (notificationrepo's visibilityPredicate), so a GlobalRecipient publish
	// must wake every local subscriber, not just one recipient's (design doc
	// 6章 last bullet).
	b := NewBroker()
	wakeA, unsubA := b.Subscribe("user-1")
	defer unsubA()
	wakeB, unsubB := b.Subscribe("user-2")
	defer unsubB()

	// Act
	b.Publish(GlobalRecipient)

	// Assert
	assertWoken(t, wakeA)
	assertWoken(t, wakeB)
}

func TestBroker_PublishCoalescesIntoAPendingWakeWithoutBlocking(t *testing.T) {
	// Arrange: nothing has drained the channel yet.
	b := NewBroker()
	wake, unsub := b.Subscribe("user-1")
	defer unsub()

	// Act: must not block even though the channel already holds an unread wake.
	done := make(chan struct{})
	go func() {
		b.Publish("user-1")
		b.Publish("user-1")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked instead of coalescing")
	}

	// Assert
	assertWoken(t, wake)
}

func TestBroker_UnsubscribeStopsFurtherWakes(t *testing.T) {
	// Arrange
	b := NewBroker()
	wake, unsub := b.Subscribe("user-1")

	// Act
	unsub()
	b.Publish("user-1")

	// Assert
	assertNotWoken(t, wake)
}

func assertWoken(t *testing.T, wake <-chan struct{}) {
	t.Helper()
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("not woken within 1s")
	}
}

func assertNotWoken(t *testing.T, wake <-chan struct{}) {
	t.Helper()
	select {
	case <-wake:
		t.Fatal("woken, want no wake")
	case <-time.After(50 * time.Millisecond):
	}
}
