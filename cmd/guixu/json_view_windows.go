package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/vivaui/viva/components"
	ui "github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"

	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// newJSONView 是内置的「JSON 格式化」工具页：输入 JSON，格式化 / 压缩 / 校验 / 复制。
// 纯本地逻辑，不联网、不读写文件；页头/滚动走 gx.PageShell，状态由视图闭包持有
// （与 newIPView 同款：装配层按 id 建一次视图，跨帧保留局部变量）。
// jsonSample 演示「保留原顺序」：键故意不按字母排，切「排序键」才会重排。
const jsonSample = `{"name":"归墟","version":"v0.2.0","tools":[{"id":"json","kind":"格式化"},{"id":"qrcode","kind":"二维码"}],"enabled":true,"count":2}`

func newJSONView() func(ui.C) {
	st := struct {
		raw, out, msg string
		bad, sorted   bool
		code          *codeeditor.Editor
	}{}
	st.code = codeeditor.New(nil) // 只读展示：行号/括号匹配开，编辑回调不接（见结果卡）
	compute := func(action string) {
		switch action {
		case "minify":
			var buf bytes.Buffer
			if err := json.Compact(&buf, []byte(st.raw)); err != nil {
				st.out, st.bad, st.msg = "", true, "不是合法 JSON："+err.Error()
				return
			}
			st.out, st.bad, st.msg = buf.String(), false, "已压缩"
		case "validate":
			if !json.Valid([]byte(strings.TrimSpace(st.raw))) {
				st.out, st.bad, st.msg = "", true, "不是合法 JSON"
				return
			}
			st.out, st.bad, st.msg = "", false, "JSON 合法 ✓"
		default: // format
			out, err := formatJSON([]byte(st.raw), "  ", st.sorted)
			if err != nil {
				st.out, st.bad, st.msg = "", true, err.Error()
				return
			}
			order := "保留原顺序"
			if st.sorted {
				order = "键已排序"
			}
			st.out, st.bad, st.msg = out, false, "已格式化（"+order+"）"
		}
	}
	return func(c ui.C) {
		shell := gx.PageShell{
			ID:      spec.FeatureJSON,
			Kind:    "开发工具",
			Title:   "JSON 格式化",
			Summary: "把 JSON 格式化、压缩或校验：纯本地处理，不联网、不改动任何文件。",
			Scroll:  func(string) string { return "滚动 JSON 工具" },
		}
		shell.View(c, func(string) {
			gx.SectionCard(c, "输入", func() {
				ui.TextArea(c, &st.raw, "", "粘贴或输入 JSON…").FillWidth().Height(200).Mono()
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Flow(c).Grow(1).Gap(8).Items(ui.Start).Children(func() {
						if ui.Button(c, "格式化").Clicked() {
							compute("format")
						}
						if ui.Button(c, "压缩").Ghost().Clicked() {
							compute("minify")
						}
						if ui.Button(c, "校验").Ghost().Clicked() {
							compute("validate")
						}
						sortLabel := "排序键：关"
						if st.sorted {
							sortLabel = "排序键：开"
						}
						if ui.Button(c, sortLabel).Ghost().Clicked() {
							st.sorted = !st.sorted
							if strings.TrimSpace(st.raw) != "" {
								compute("format")
							}
						}
						if ui.Button(c, "载入示例").Ghost().Clicked() {
							st.raw = jsonSample
							compute("format")
						}
						if ui.Button(c, "清空").Ghost().Clicked() {
							st.raw, st.out, st.msg, st.bad = "", "", "", false
						}
					})
					ui.Text(c, fmt.Sprintf("%d 字符", len([]rune(st.raw)))).Muted()
				})
				if st.msg != "" {
					line := ui.Wrap(c, st.msg)
					if st.bad {
						line.Color(c.Theme().Danger)
					} else {
						line.Muted()
					}
				} else if st.raw == "" {
					ui.Wrap(c, "粘贴 JSON 后点「格式化」，或点「载入示例」快速体验。").Muted()
				}
			})
			if st.out != "" {
				gx.SectionCard(c, "结果", func() {
					ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("%d 字符", len([]rune(st.out)))).Muted()
						ui.Spacer(c).Grow(1)
						if ui.Button(c, "复制结果").Outline().Clicked() {
							if err := ui.SetClipboardText(st.out); err != nil {
								st.bad, st.msg = true, "复制失败："+err.Error()
							} else {
								st.bad, st.msg = false, "结果已复制到剪贴板"
							}
						}
					})
					col := pickJSONColors(*c.Theme())
					st.code.Snapshot.Value = st.out
					st.code.Snapshot.ReadOnly = true
					st.code.Snapshot.Language = "json"
					st.code.Snapshot.Highlight = func(_, line string, dst []components.CodeEditorRun) []components.CodeEditorRun {
						return highlightJSONLine(line, col, dst)
					}
					codeeditor.View(c, "结果", st.code).FillWidth().Height(300)
				})
			}
		})
	}
}

// formatJSON 把一段 JSON 重排缩进输出：默认保留对象键的原始顺序（json.Decoder
// 令牌流手写）；sortKeys 为真时改走标准库 MarshalIndent（Go 对 map 键按字母排序）。
// 数字经 UseNumber 原样保留，不被 float 重新格式化。非法输入或尾随多余内容返回错误。
func formatJSON(data []byte, indent string, sortKeys bool) (string, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "", fmt.Errorf("请输入 JSON")
	}
	if sortKeys {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return "", fmt.Errorf("解析失败：%v", err)
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			return "", fmt.Errorf("JSON 之后还有多余内容")
		}
		out, err := json.MarshalIndent(v, "", indent)
		if err != nil {
			return "", fmt.Errorf("格式化失败：%v", err)
		}
		return string(out), nil
	}
	if !json.Valid(trimmed) {
		return "", fmt.Errorf("不是合法 JSON")
	}
	var buf bytes.Buffer
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := writeJSONValue(&buf, dec, 0, indent); err != nil {
		return "", fmt.Errorf("解析失败：%v", err)
	}
	if _, err := dec.Token(); err == nil {
		return "", fmt.Errorf("JSON 之后还有多余内容")
	}
	return buf.String(), nil
}

// writeJSONValue 沿令牌流把当前值（含子结构）按缩进写入 buf，保留出现顺序。
func writeJSONValue(buf *bytes.Buffer, dec *json.Decoder, depth int, indent string) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		b, err := json.Marshal(tok) // 标量：json.Number / string / bool / nil
		if err != nil {
			return err
		}
		buf.Write(b)
		return nil
	}
	switch delim {
	case '{':
		buf.WriteByte('{')
		if !dec.More() {
			if err := closeDelim(dec, '}'); err != nil {
				return err
			}
			buf.WriteByte('}')
			return nil
		}
		for i := 0; dec.More(); i++ {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
			writeIndent(buf, depth+1, indent)
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := keyTok.(string)
			if !ok {
				return fmt.Errorf("对象的键必须是字符串")
			}
			kb, err := json.Marshal(key)
			if err != nil {
				return err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			buf.WriteByte(' ')
			if err := writeJSONValue(buf, dec, depth+1, indent); err != nil {
				return err
			}
		}
		if err := closeDelim(dec, '}'); err != nil {
			return err
		}
		buf.WriteByte('\n')
		writeIndent(buf, depth, indent)
		buf.WriteByte('}')
	case '[':
		buf.WriteByte('[')
		if !dec.More() {
			if err := closeDelim(dec, ']'); err != nil {
				return err
			}
			buf.WriteByte(']')
			return nil
		}
		for i := 0; dec.More(); i++ {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
			writeIndent(buf, depth+1, indent)
			if err := writeJSONValue(buf, dec, depth+1, indent); err != nil {
				return err
			}
		}
		if err := closeDelim(dec, ']'); err != nil {
			return err
		}
		buf.WriteByte('\n')
		writeIndent(buf, depth, indent)
		buf.WriteByte(']')
	default:
		return fmt.Errorf("意外的 JSON 分隔符 %v", delim)
	}
	return nil
}

// closeDelim 消费并核对一个闭合分隔符令牌。json.Decoder 把 '{' '}' '[' ']' 都当
// 令牌发出；手写缩进时若不消费闭合符，其会滞留令牌流，令 formatJSON 的尾随检查
// 误报「JSON 之后还有多余内容」——任何对象/数组都格式化不出来。
func closeDelim(dec *json.Decoder, want byte) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := t.(json.Delim); !ok || byte(d) != want {
		return fmt.Errorf("缺少配对的 %c", want)
	}
	return nil
}

func writeIndent(buf *bytes.Buffer, depth int, indent string) {
	for range depth {
		buf.WriteString(indent)
	}
}
