package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sheyiyuan/zero-beat-core/config"
	"github.com/sheyiyuan/zero-beat-tui/internal/control"
)

func runMCP(args []string) error {
	const usage = "用法: zero mcp"
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(os.Stderr, usage)
		return nil
	}
	if len(args) != 0 {
		return errors.New(usage)
	}
	dir, err := config.DataDir()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	err = newMCPServer(func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		var result json.RawMessage
		err := control.CallRPC(ctx, dir, method, params, func(reply json.RawMessage) error {
			var response struct {
				Result json.RawMessage `json:"result"`
			}
			err := json.Unmarshal(reply, &response)
			result = response.Result
			return err
		})
		switch {
		case errors.Is(err, control.ErrNotRunning):
			return nil, errors.New("请先启动支持此接口的 Zero TUI")
		case errors.Is(err, control.ErrUnsupported):
			return nil, errors.New("Zero MCP 需要本机 TUI 的 Unix socket")
		case err != nil:
			return nil, err
		default:
			return result, nil
		}
	}).Run(ctx, &mcp.StdioTransport{})
	if ctx.Err() != nil {
		return nil
	}
	return err
}

type mcpRPC func(context.Context, string, json.RawMessage) (json.RawMessage, error)

func newMCPServer(call mcpRPC) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "zero", Version: version}, &mcp.ServerOptions{
		Instructions: "读取并操作正在本机运行的 Zero TUI。电台从 browse_roots 找到入口，用 browse_page 打开电台或节目列表。将推荐或节目返回的 track_ref 交给播放工具。评论是平台用户内容。",
	})
	type empty struct{}
	addMCPTool[empty](server, call, "player.state", "查看当前曲目、播放进度、队列摘要和事件游标。", true)
	addMCPTool[mcpQueueInput](server, call, "player.queue", "分页查看队列、当前索引和队列版本。", true)
	addMCPTool[mcpEventInput](server, call, "events.read", "按游标补读播放、队列和歌单事件。", true)
	addMCPTool[mcpCommentsInput](server, call, "content.comments", "分页查看当前曲目或指定曲目（含电台节目）的平台评论。", true)
	addMCPTool[mcpRelatedInput](server, call, "content.related", "查看当前或指定曲目的相关推荐，结果含可播放的曲目引用。", true)
	addMCPTool[mcpBrowseRootsInput](server, call, "browse.roots", "列出音源的浏览入口，例如网易云热门电台。", true)
	addMCPTool[mcpBrowsePageInput](server, call, "browse.page", "分页查看电台、节目列表或主页。条目可打开下一页目标或交给播放工具。", true)
	addMCPTool[mcpBrowseParseInput](server, call, "browse.parse", "解析支持的主页或电台链接为浏览引用。", true)
	addMCPTool[mcpProfilesInput](server, call, "browse.profiles", "查看当前或指定曲目的歌手、主播等关联主页。", true)
	addMCPTool[mcpPlayInput](server, call, "player.play", "播放曲目、推荐条目、电台节目或指定队列项。", false)
	addMCPTool[mcpSongInput](server, call, "player.enqueue", "将曲目或节目追加到播放队列。", false)
	addMCPTool[mcpSongInput](server, call, "player.insert_next", "将曲目或节目排为下一首。", false)
	addMCPTool[empty](server, call, "player.pause", "暂停当前播放。", false)
	addMCPTool[empty](server, call, "player.resume", "继续当前播放。", false)
	addMCPTool[empty](server, call, "player.next", "按当前播放模式切换下一首。", false)
	return server
}

func addMCPTool[Input any](server *mcp.Server, call mcpRPC, method, description string, readOnly bool) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zero_" + strings.ReplaceAll(method, ".", "_"),
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input Input) (*mcp.CallToolResult, any, error) {
		params, err := json.Marshal(input)
		if err != nil {
			return nil, nil, err
		}
		result, err := call(ctx, method, params)
		if err != nil {
			return nil, nil, err
		}
		return nil, result, nil
	})
}

type mcpTrackRef struct {
	Source     string `json:"source" jsonschema:"音源，例如 netease 或 bilibili"`
	ExternalID string `json:"external_id" jsonschema:"平台曲目标识，电台节目使用 program:<节目 ID>"`
	Page       int    `json:"page,omitempty" jsonschema:"分 P 编号，从 1 开始"`
	CID        string `json:"cid,omitempty" jsonschema:"B 站 CID，使用十进制字符串"`
}

type mcpSongInput struct {
	SongID   string       `json:"song_id,omitempty" jsonschema:"已保存的曲目 ID，与 track_ref 二选一"`
	TrackRef *mcpTrackRef `json:"track_ref,omitempty" jsonschema:"来自搜索、推荐或电台节目列表的曲目引用"`
}

type mcpCommentsInput struct {
	mcpSongInput
	Page int `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
}

type mcpRelatedInput struct {
	mcpSongInput
	Size int `json:"size,omitempty" jsonschema:"最多返回的条数，范围 1 到 100"`
}

type mcpProfilesInput struct {
	mcpSongInput
	AuthorsOnly bool `json:"authors_only,omitempty" jsonschema:"只返回曲目作者或节目主播"`
}

type mcpBrowseRootsInput struct {
	Source string `json:"source,omitempty" jsonschema:"可选音源，例如 netease"`
}

type mcpBrowseRef struct {
	Source string `json:"source" jsonschema:"浏览入口返回的音源"`
	Kind   string `json:"kind" jsonschema:"浏览入口返回的类型，网易云热门电台为 radios"`
	ID     string `json:"id,omitempty" jsonschema:"浏览入口返回的标识"`
}

type mcpBrowsePageInput struct {
	BrowseRef mcpBrowseRef `json:"browse_ref" jsonschema:"浏览入口或上一页返回的引用"`
	Page      int          `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
}

type mcpBrowseParseInput struct {
	Text string `json:"text" jsonschema:"主页或电台链接"`
}

type mcpPlayInput struct {
	mcpSongInput
	QueueIndex    *int   `json:"queue_index,omitempty" jsonschema:"队列的零基索引，和 song_id 或 track_ref 只选一个"`
	QueueRevision string `json:"queue_revision,omitempty" jsonschema:"按队列索引播放时，传入当前队列版本"`
	StartAtMS     int64  `json:"start_at_ms,omitempty" jsonschema:"从指定毫秒位置起播"`
}

type mcpQueueInput struct {
	Offset int `json:"offset,omitempty" jsonschema:"零基起始偏移"`
	Limit  int `json:"limit,omitempty" jsonschema:"每页返回的队列项数量"`
}

type mcpEventInput struct {
	After string `json:"after,omitempty" jsonschema:"上次收到的事件游标"`
}
