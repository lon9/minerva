package main

import (
	"net"
	"net/http"
	"testing"
)

func TestListenAllReleasesEveryAddressWhenOneIsTaken(t *testing.T) {
	// Arrange
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := probe.Addr().String()
	_ = probe.Close()

	// Act
	_, err = listenAll(listenerSpec{free, &http.Server{}}, listenerSpec{taken.Addr().String(), &http.Server{}})

	// Assert
	if err == nil {
		t.Fatal("listenAll succeeded on an address in use")
	}
	again, err := net.Listen("tcp", free)
	if err != nil {
		t.Fatalf("the free address is still held: %v", err)
	}
	_ = again.Close()
}
