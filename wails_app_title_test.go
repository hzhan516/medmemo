package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/pkg/models"
)

func answerTitles(o *outbound) {
	o.capture.reply = func(body string) (int, string) {
		if strings.Contains(body, "简短标题") {
			return http.StatusOK, "睡眠问题"
		}
		return http.StatusOK, "可以先注意休息。"
	}
}

func titleRequests(o *outbound) int {
	count := 0
	for _, body := range o.capture.sent() {
		if strings.Contains(body, "简短标题") {
			count++
		}
	}
	return count
}

func TestTitle_ApprovedReplayGeneratesOne(t *testing.T) {
	o := newOutbound(t)
	answerTitles(o)
	req, confirm := degradedSend(t, o)
	require.Zero(t, titleRequests(o))
	req.ApprovalToken, _ = confirm["token"].(string)

	require.NoError(t, o.app.SendMessageStream(req))

	o.app.titleWork.Wait()
	assert.Equal(t, 1, titleRequests(o))
}

func TestTitle_ConcurrentTurnsAndOtherConversations(t *testing.T) {
	o := newOutbound(t)
	answerTitles(o)
	first, second := o.conversation(t), o.conversation(t)
	var wg sync.WaitGroup
	for _, req := range []SendMessageRequest{
		request(first, "a1", "睡不着"), request(first, "a2", "睡不着"), request(second, "a3", "睡不着"),
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, o.app.SendMessageStream(req))
		}()
	}

	wg.Wait()

	o.app.titleWork.Wait()
	assert.Equal(t, 2, titleRequests(o), "one per conversation")
	assert.Equal(t, "睡眠问题", o.title(t, first))
	assert.Equal(t, "睡眠问题", o.title(t, second))
}

type unsavableTitles struct{ port.ConversationRepository }

func (unsavableTitles) ApplyAutoTitle(context.Context, models.ConversationID, string, string) (bool, error) {
	return false, errors.New("synthetic write failure")
}

func TestTitle_WriteFailureEmitsNothing(t *testing.T) {
	o := newOutbound(t)
	answerTitles(o)
	o.app.convRepo = unsavableTitles{o.app.convRepo}
	conv := o.conversation(t)

	require.NoError(t, o.app.SendMessageStream(request(conv, "a1", "睡不着")))

	assert.Empty(t, o.title(t, conv))
	assert.Nil(t, o.last("chat:title:generated"))
}
