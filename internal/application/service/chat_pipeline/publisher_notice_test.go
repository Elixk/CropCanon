package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPublisherNoticeModelMessages(t *testing.T) {
	const ox = "https://academic.oup.com/example/article/123"
	const wiley = "https://example.onlinelibrary.wiley.com/doi/10.0000/example"
	for _, tc := range []struct{ name, url, notice string }{
		{"oup", ox, "Downloaded from " + ox + " by Example University user on 03 January 2025"},
		{"guest", ox, "Downloaded from " + ox + " by guest on 3 May 2025"},
		{"wiley", wiley, "Downloaded from " + wiley + " by Example University, Wiley Online Library on [03/01/2025]"},
		{"anonymous", wiley, "Downloaded from " + wiley + ", Wiley Online Library on [3/1/2025]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "甘蔗研究。 " + tc.notice + " See the Terms and Conditions. 2023 年产量为 42 吨。"
			h := cultureDoc("sample", body)
			cm := cultureRequest("甘蔗研究")
			cm.SummaryConfig.ContextTemplate = "{{contexts}}\n{{query}}"
			cm.MergeResult = []*types.SearchResult{h}
			em := NewEventManager()
			NewPluginIntoChatMessage(em, nil, nil)
			require.Nil(t, em.Trigger(context.Background(), types.INTO_CHAT_MESSAGE, cm))
			msgs, _ := prepareMessagesWithModelContext(context.Background(), cm)
			parts := []string{cm.RenderedContexts, cm.UserContent}
			for _, m := range msgs {
				parts = append(parts, m.Content)
			}
			for _, s := range []string{parts[0], parts[1], strings.Join(parts[2:], " ")} {
				require.NotContains(t, s, "Example University")
				require.NotContains(t, s, "Downloaded from")
				require.NotContains(t, s, "by guest")
				require.Contains(t, s, tc.url)
				require.Contains(t, s, "甘蔗研究。")
				require.Contains(t, s, "See the Terms and Conditions.")
				require.Contains(t, s, "2023 年产量为 42 吨。")
			}
			require.Equal(t, body, h.Content)
		})
	}
}

func TestPublisherNoticePreservesOrdinarySources(t *testing.T) {
	for _, s := range []string{
		"Data downloaded from https://academic.oup.com/example/article/123 by the research team in 2024.",
		"Downloaded from https://academic.oup.com.example.org/a by guest on 01 June 2025",
		"Downloaded from https://example.org/archive by guest on 01 June 2025",
		"下载地址：https://onlinelibrary.wiley.com/doi/10.0000/example。原文见第 7 页。",
		"Downloaded from https://academic.oup.com/a by an author. Results were published by another user on 01 June 2025.",
	} {
		require.Equal(t, s, getEnrichedPassageForChat(context.Background(), cultureDoc("x", s)))
	}
}
