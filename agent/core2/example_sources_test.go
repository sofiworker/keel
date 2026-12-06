package core2_test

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

	"github.com/sofiworker/keel/agent/core2"
)

func ExampleAgent_Chat() {
	agent, err := core2.NewAgent(exampleSimpleBinding(), core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	// Chat creates temporary execution state and skips persistent session I/O.
	snapshot, err := agent.Chat(context.Background(), core2.Message{Role: core2.User, Content: "single input"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(snapshot.Turns[0].Messages[1].Content)
	// Output: received: single input
}

func ExampleAgent_Run_failure() {
	agent, err := core2.NewAgent(core2.Binding{Model: core2.Model{ID: "failure"}, Client: core2.ClientFunc(func(context.Context, core2.Request) (core2.Response, error) {
		return core2.Response{}, fmt.Errorf("example model unavailable")
	})}, core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()
	err = agent.Run(ctx, exampleSource("failure", "question"), nil)
	// A model failure terminates its Turn. Run can still drain further inputs.
	// Check both the Run error and the committed Turn status.
	fmt.Println("循环正常排空:", err == nil)
	snapshot, err := agent.Checkpoint(ctx)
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
	agent, err := core2.NewAgent(exampleSimpleBinding(), core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	// Use os.Open for a real file. FileSource borrows the reader, whose owner
	// coordinates Close if a blocking read must be cancelled.
	source := core2.FileSource{Reader: strings.NewReader("{\"Role\":\"user\",\"Content\":\"first\"}\n{\"Role\":\"user\",\"Content\":\"second\"}\n")}
	if err := agent.Run(context.Background(), source, examplePrintReplies()); err != nil {
		fmt.Println(err)
	}
	// Output:
	// received: first
	// received: second
}

func ExampleTextChanSource() {
	agent, err := core2.NewAgent(exampleSimpleBinding(), core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	inputs := make(chan string, 2)
	inputs <- "first"
	inputs <- "second"
	close(inputs)

	dispatch := core2.NewChanDispatch(16)
	if err := agent.Run(context.Background(), core2.TextChanSource{Ch: inputs}, dispatch); err != nil {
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
	agent, err := core2.NewAgent(exampleSimpleBinding(), core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := agent.Run(context.Background(), core2.TopicSource{Subscription: subscription}, nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(context.Background())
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

func (s *exampleSubscription) Receive(ctx context.Context) (core2.QueuedMessage, error) {
	if err := ctx.Err(); err != nil {
		return core2.QueuedMessage{}, err
	}
	if s.received == 2 {
		return core2.QueuedMessage{}, io.EOF
	}
	s.received++
	return core2.QueuedMessage{ID: "topic-partition-0-offset-1", Value: core2.InputMessage{
		Message: core2.Message{Role: core2.User, Content: "topic message"},
		Ack:     func(context.Context) error { s.acknowledged.Add(1); return nil },
	}}, nil
}

func ExampleHTTPSource() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	source := core2.NewHTTPSource()
	defer source.Close()
	agent, err := core2.NewAgent(exampleSimpleBinding(), core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, source, nil) }()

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
	snapshot, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("HTTP 已排队:", accepted, "已完成:", snapshot.Turns[0].Status)
	// Output: HTTP 已排队: true 已完成: completed
}

func ExampleAgent_CancelTurn() {
	started := make(chan struct{})
	agent, err := core2.NewAgent(core2.Binding{Model: core2.Model{ID: "cancel"}, Client: core2.ClientFunc(func(ctx context.Context, _ core2.Request) (core2.Response, error) {
		close(started)
		<-ctx.Done()
		return core2.Response{}, ctx.Err()
	})}, core2.WithPrompt(core2.StaticPrompt("Answer briefly.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	source := core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
		if _, err := input.Enqueue(ctx, core2.QueuedMessage{ID: "cancel", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "long task"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		snapshot, err := agent.Checkpoint(ctx)
		if err != nil {
			return err
		}
		return agent.CancelTurn(ctx, snapshot.ActiveTurnID)
	})
	if err := agent.Run(ctx, source, nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(snapshot.Turns[0].Status)
	// Output: interrupted
}

func ExampleNewQueue() {
	ctx := context.Background()
	queue := core2.NewQueue[string](4)
	_, err := queue.EnqueueBatch(ctx, []core2.QueueItem[string]{
		{ID: "normal", Value: "normal"},
		{ID: "next", Priority: core2.Next, Value: "next"},
		{ID: "immediate", Priority: core2.Immediate, Value: "immediate"},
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

func exampleSimpleBinding() core2.Binding {
	return core2.Binding{Model: core2.Model{ID: "simple"}, Client: core2.ClientFunc(func(_ context.Context, request core2.Request) (core2.Response, error) {
		for i := len(request.Messages) - 1; i >= 0; i-- {
			if request.Messages[i].Role == core2.User {
				return exampleAnswer("received: " + request.Messages[i].Content), nil
			}
		}
		return core2.Response{}, core2.ErrInput
	})}
}

func examplePrintReplies() core2.Dispatch {
	return core2.DispatchFunc(func(_ context.Context, notification core2.Notification) error {
		if notification.Event != nil && notification.Event.Kind == "TurnFinished" && notification.Event.Message != nil {
			fmt.Println(notification.Event.Message.Content)
		}
		return nil
	})
}
