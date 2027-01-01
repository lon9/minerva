package project_test

import (
	"context"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockTaskServer struct {
	projectv1.UnimplementedProjectServiceServer
	got []string
}

func (m *mockTaskServer) CreateTask(_ context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	m.got = append(m.got, "create "+req.ProjectId+" "+req.Description)
	return &projectv1.Task{TaskId: "t1"}, nil
}

func (m *mockTaskServer) GetTask(_ context.Context, req *projectv1.GetTaskRequest) (*projectv1.Task, error) {
	m.got = append(m.got, "get "+req.ProjectId+" "+req.TaskId)
	return &projectv1.Task{TaskId: req.TaskId}, nil
}

func (m *mockTaskServer) ListTasks(_ context.Context, req *projectv1.ListTasksRequest) (*projectv1.ListTasksResponse, error) {
	if req.PageToken == "" {
		return &projectv1.ListTasksResponse{Tasks: []*projectv1.Task{{TaskId: "t2"}}, NextPageToken: "t2"}, nil
	}
	return &projectv1.ListTasksResponse{Tasks: []*projectv1.Task{{TaskId: "t1"}}}, nil
}

func (m *mockTaskServer) ExtendTask(_ context.Context, req *projectv1.ExtendTaskRequest) (*projectv1.Task, error) {
	m.got = append(m.got, "extend "+req.TaskId)
	return &projectv1.Task{TaskId: req.TaskId}, nil
}

func (m *mockTaskServer) CloseTask(_ context.Context, req *projectv1.CloseTaskRequest) (*projectv1.Task, error) {
	m.got = append(m.got, "close "+req.TaskId)
	return &projectv1.Task{TaskId: req.TaskId}, nil
}

func TestTaskMethods_SendTheirArgumentsAndIterateEveryPage(t *testing.T) {
	// Arrange
	mock := &mockTaskServer{}
	client := newTestClient(t, mock)
	ctx := context.Background()

	// Act
	_, createErr := client.CreateTask(ctx, &projectv1.CreateTaskRequest{ProjectId: "p1", Description: "d"})
	_, getErr := client.GetTask(ctx, "p1", "t1")
	_, extendErr := client.ExtendTask(ctx, &projectv1.ExtendTaskRequest{ProjectId: "p1", TaskId: "t1", TtlSeconds: 600})
	_, closeErr := client.CloseTask(ctx, "t1")
	var listed []string
	for task, err := range client.ListTasks(ctx, "p1") {
		if err != nil {
			t.Fatalf("ListTasks: %v", err)
		}
		listed = append(listed, task.TaskId)
	}

	// Assert
	for _, err := range []error{createErr, getErr, extendErr, closeErr} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"create p1 d", "get p1 t1", "extend t1", "close t1"}
	if len(mock.got) != len(want) {
		t.Fatalf("server received %v, want %v", mock.got, want)
	}
	for i := range want {
		if mock.got[i] != want[i] {
			t.Fatalf("server received %v, want %v", mock.got, want)
		}
	}
	if len(listed) != 2 || listed[0] != "t2" || listed[1] != "t1" {
		t.Fatalf("listed = %v", listed)
	}
}
