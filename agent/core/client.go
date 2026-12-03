package core

import (
	"fmt"
	"io"
	"net/http"
)

type Client struct {
	client *http.Client
}

func NewClient() *Client {
	return &Client{
		client: &http.Client{
			Transport: &http.Transport{},
		},
	}
}

func (c *Client) Do(req *http.Request) (*http.Response, error) {
	return c.client.Do(req)
}

func (c *Client) Send(msg *Message) (Message, error) {
	req := &http.Request{}
	response, err := c.Do(req)
	if err != nil {
		return Message{}, err
	}
	defer response.Body.Close()
	bytes, err := io.ReadAll(response.Body)
	if err != nil {
		return Message{}, err
	}
	fmt.Println(string(bytes))
	return Message{}, err
}
