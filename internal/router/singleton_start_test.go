package router

import (
	"context"
	"testing"
	"testing/synctest"
)

// Hold the first subscriber between spawning a service and registering
// it. A second subscriber must wait for that instance, even when the
// service has not yet dialed the router.
func TestConcurrentSingletonStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewRouter(Config{}, NewRegistry(), nil)
		ctx := context.Background()
		_, release, err := r.claimSingleton(ctx, NotifyAppID)
		if err != nil || release == nil {
			t.Fatalf("first claim: %v", err)
		}
		result := make(chan *AppInstance, 1)
		go func() {
			inst, err := r.spawnAndRun(ctx, &Entry{Manifest: notifyManifest()}, false)
			if err != nil {
				t.Errorf("waiting subscriber: %v", err)
			}
			result <- inst
		}()
		synctest.Wait()
		if len(result) != 0 {
			t.Fatal("subscriber returned before registration")
		}
		inst := &AppInstance{InstanceID: "notify", Manifest: notifyManifest()}
		r.registerApp(inst)
		release()
		if got := <-result; got != inst {
			t.Fatalf("subscriber got %p, want %p", got, inst)
		}
	})
}

func TestSingletonStartFailureAndCancellation(t *testing.T) {
	r := NewRouter(Config{}, NewRegistry(), nil)
	ctx := context.Background()
	_, release, err := r.claimSingleton(ctx, NotifyAppID)
	if err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := r.claimSingleton(wait, NotifyAppID); err != context.Canceled {
		t.Fatalf("wait: %v", err)
	}
	release()
	_, retry, err := r.claimSingleton(ctx, NotifyAppID)
	if err != nil || retry == nil {
		t.Fatalf("retry: %v", err)
	}
	retry()
}
