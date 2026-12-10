package client

import (
	"context"
	"net/url"
	"strconv"

	"github.com/irootkernel/haepari/internal/managed"
)

// Jobs returns the legacy page. Without Active its request bytes are those of
// v0.1.1; Active requires observer-reads/v1 and sends no request otherwise.
func (c *Client) Jobs(ctx context.Context, q managed.JobsQuery) (managed.JobsPage, Envelope, error) {
	var page managed.JobsPage
	values, err := c.jobsValues(q, false)
	if err != nil {
		return page, Envelope{}, err
	}
	envelope, err := c.call(ctx, "GET", "/v1/jobs?"+values.Encode(), nil, &page)
	return page, envelope, err
}

// AttributedJobs adds suite and context_refs to each entry.
func (c *Client) AttributedJobs(ctx context.Context, q managed.JobsQuery) (managed.AttributedJobsPage, Envelope, error) {
	var page managed.AttributedJobsPage
	values, err := c.jobsValues(q, true)
	if err != nil {
		return page, Envelope{}, err
	}
	envelope, err := c.call(ctx, "GET", "/v1/jobs?"+values.Encode(), nil, &page)
	return page, envelope, err
}

func (c *Client) jobsValues(q managed.JobsQuery, attribution bool) (url.Values, error) {
	values := url.Values{"resource": {q.Resource}, "state": {q.State}, "cursor": {q.Cursor}, "limit": {strconv.Itoa(q.Limit)}}
	if q.Active || attribution {
		if err := c.requireCapability(managed.ObserverReadsCapability); err != nil {
			return nil, err
		}
	}
	if q.Active {
		values.Set("active", "1")
	}
	if attribution {
		values.Set("attribution", "1")
	}
	return values, nil
}
func (c *Client) Resources(ctx context.Context, cursor string, limit int) (managed.ResourcesPage, Envelope, error) {
	var page managed.ResourcesPage
	values := url.Values{"cursor": {cursor}, "limit": {strconv.Itoa(limit)}}
	envelope, err := c.call(ctx, "GET", "/v1/resources?"+values.Encode(), nil, &page)
	return page, envelope, err
}

func (c *Client) Cancel(ctx context.Context, q managed.CancelRequest) (managed.CancelReceipt, Envelope, error) {
	var receipt managed.CancelReceipt
	envelope, err := c.call(ctx, "POST", "/v1/jobs/"+url.PathEscape(q.JobID)+"/cancel", q, &receipt)
	return receipt, envelope, err
}
