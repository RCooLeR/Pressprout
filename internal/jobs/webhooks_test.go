package jobs

import (
	"net/http"
	"sync"
	"testing"
)

func TestWebhookClientSharedAcrossWorkers(t *testing.T) {
	var pool Pool
	const workers = 32
	clients := make(chan *http.Client, workers)
	var group sync.WaitGroup
	for range workers {
		group.Go(func() { clients <- pool.getWebhookClient() })
	}
	group.Wait()
	close(clients)
	client := pool.getWebhookClient()
	defer client.CloseIdleConnections()
	for got := range clients {
		if got != client {
			t.Fatal("workers did not share the default webhook client")
		}
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.IdleConnTimeout <= 0 || transport.MaxIdleConns <= 0 {
		t.Fatal("default webhook transport has unbounded idle connections")
	}
	custom := &http.Client{}
	pool.SetWebhookClient(custom)
	if pool.getWebhookClient() != custom {
		t.Fatal("custom webhook client was replaced")
	}
	pool.SetWebhookClient(nil)
	reset := pool.getWebhookClient()
	defer reset.CloseIdleConnections()
	if reset == custom || reset != pool.getWebhookClient() {
		t.Fatal("reset default client was not shared")
	}
}
