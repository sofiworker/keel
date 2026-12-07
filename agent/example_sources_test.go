package agent_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/agent"
)

func ExampleAgent_Chat() {
	runner, err := agent.NewAgent(exampleSimpleBinding(), agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	// Chat creates temporary execution state and skips persistent session I/O.
	snapshot, err := runner.Chat(context.Background(), agent.Message{Role: agent.User, Content: "single input"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(snapshot.Turns[0].Messages[1].Content)
	// Output: received: single input
}

func ExampleAgent_Run_failure() {
	runner, err := agent.NewAgent(agent.Binding{Model: agent.Model{ID: "failure"}, Client: agent.ClientFunc(func(context.Context, agent.Request) (agent.Response, error) {
		return agent.Response{}, fmt.Errorf("example model unavailable")
	})}, agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()
	err = runner.Run(ctx, exampleSource("failure", "question"), nil)
	// A model failure terminates its Turn. Run can still drain further inputs.
	// Check both the Run error and the committed Turn status.
	fmt.Println("循环正常排空:", err == nil)
	snapshot, err := runner.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("本轮:", snapshot.Turns[0].Status)
	fmt.Println("原因:", snapshot.Turns[0].Failure)
	// Output:
	// 循环正常排空: true
	// 本轮: failed
	// 原因: example model unavailable
}

func ExampleFileSource() {
	runner, err := agent.NewAgent(exampleSimpleBinding(), agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	// Use os.Open for a real file. FileSource borrows the reader, whose owner
	// coordinates Close if a blocking read must be cancelled.
	source := agent.FileSource{Reader: strings.NewReader("{\"Role\":\"user\",\"Content\":\"first\"}\n{\"Role\":\"user\",\"Content\":\"second\"}\n")}
	if err := runner.Run(context.Background(), source, examplePrintReplies()); err != nil {
		fmt.Println(err)
	}
	// Output:
	// received: first
	// received: second
}

func ExampleTextChanSource() {
	runner, err := agent.NewAgent(exampleSimpleBinding(), agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	inputs := make(chan string, 2)
	inputs <- "first"
	inputs <- "second"
	close(inputs)

	dispatch := agent.NewChanDispatch(16)
	if err := runner.Run(context.Background(), agent.TextChanSource{Ch: inputs}, dispatch); err != nil {
		fmt.Println(err)
		return
	}
	dispatch.Close()

	for n := range dispatch.C() {
		if n.Event != nil && n.Event.Kind == "TurnFinished" && n.Event.Message != nil {
			fmt.Println(n.Event.Message.Content)
		}
	}
	// Output:
	// received: first
	// received: second
}

func ExampleTopicSource() {
	subscription := &exampleSubscription{}
	runner, err := agent.NewAgent(exampleSimpleBinding(), agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := runner.Run(context.Background(), agent.TopicSource{Subscription: subscription}, nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(context.Background())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("重复投递后的轮数:", len(snapshot.Turns), "确认数:", subscription.acknowledged.Load())
	// Output: 重复投递后的轮数: 1 确认数: 2
}

type exampleSubscription struct {
	received     int
	acknowledged atomic.Int32
}

func (s *exampleSubscription) Receive(ctx context.Context) (agent.QueuedMessage, error) {
	if err := ctx.Err(); err != nil {
		return agent.QueuedMessage{}, err
	}
	if s.received == 2 {
		return agent.QueuedMessage{}, io.EOF
	}
	s.received++
	return agent.QueuedMessage{ID: "topic-partition-0-offset-1", Value: agent.InputMessage{
		Message: agent.Message{Role: agent.User, Content: "topic message"},
		Ack:     func(context.Context) error { s.acknowledged.Add(1); return nil },
	}}, nil
}

func ExampleHTTPSource() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	source := agent.NewHTTPSource()
	defer source.Close()
	runner, err := agent.NewAgent(exampleSimpleBinding(), agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, source, nil) }()

	// The same handler can be registered on the application's HTTP server.
	// This example retries the startup-only 503 until Source.Run attaches it.
	var accepted bool
	for ctx.Err() == nil {
		request := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"ID":"http-1","Message":{"Role":"user","Content":"HTTP input"}}`)).WithContext(ctx)
		writer := httptest.NewRecorder()
		source.ServeHTTP(writer, request)
		if writer.Code == http.StatusAccepted {
			accepted = true
			break
		}
		if writer.Code != http.StatusServiceUnavailable {
			fmt.Println(writer.Code, writer.Body.String())
			return
		}
		timer := time.NewTimer(time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}
	source.Close() // Close input, then let Agent.Run drain the accepted request.
	if err := <-done; err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("HTTP 已排队:", accepted, "已完成:", snapshot.Turns[0].Status)
	// Output: HTTP 已排队: true 已完成: completed
}

func ExampleAgent_CancelTurn() {
	started := make(chan struct{})
	runner, err := agent.NewAgent(agent.Binding{Model: agent.Model{ID: "cancel"}, Client: agent.ClientFunc(func(ctx context.Context, _ agent.Request) (agent.Response, error) {
		close(started)
		<-ctx.Done()
		return agent.Response{}, ctx.Err()
	})}, agent.WithPrompt(agent.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	source := agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
		if _, err := input.Enqueue(ctx, agent.QueuedMessage{ID: "cancel", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "long task"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		snapshot, err := runner.Checkpoint(ctx)
		if err != nil {
			return err
		}
		return runner.CancelTurn(ctx, snapshot.ActiveTurnID)
	})
	if err := runner.Run(ctx, source, nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(snapshot.Turns[0].Status)
	// Output: interrupted
}

func ExampleNewQueue() {
	ctx := context.Background()
	queue := agent.NewQueue[string](4)
	_, err := queue.EnqueueBatch(ctx, []agent.QueueItem[string]{
		{ID: "normal", Value: "normal"},
		{ID: "next", Priority: agent.Next, Value: "next"},
		{ID: "immediate", Priority: agent.Immediate, Value: "immediate"},
		{ID: "remove", Value: "remove"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := queue.Replace("next", "changed next"); err != nil {
		fmt.Println(err)
		return
	}
	if _, err := queue.Remove("remove"); err != nil {
		fmt.Println(err)
		return
	}
	queue.Close()
	items, err := queue.DequeueBatch(ctx, 4)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, item := range items {
		fmt.Println(item.Value)
	}
	_, err = queue.Dequeue(ctx)
	fmt.Println("已排空:", errors.Is(err, io.EOF))
	// Output:
	// immediate
	// changed next
	// normal
	// 已排空: true
}

func exampleSimpleBinding() agent.Binding {
	return agent.Binding{Model: agent.Model{ID: "simple"}, Client: agent.ClientFunc(func(_ context.Context, request agent.Request) (agent.Response, error) {
		for i := len(request.Messages) - 1; i >= 0; i-- {
			if request.Messages[i].Role == agent.User {
				return exampleAnswer("received: " + request.Messages[i].Content), nil
			}
		}
		return agent.Response{}, agent.ErrInput
	})}
}

func examplePrintReplies() agent.Dispatch {
	return agent.DispatchFunc(func(_ context.Context, notification agent.Notification) error {
		if notification.Event != nil && notification.Event.Kind == "TurnFinished" && notification.Event.Message != nil {
			fmt.Println(notification.Event.Message.Content)
		}
		return nil
	})
}
