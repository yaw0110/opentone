// Package sharecmd is `opentone-sidecar share`: it makes the setup code and the opentone:// link that
// hand a setup to someone else (docs/wiki/platform/open-link.md).
package sharecmd

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/setup"
)

const usage = `用法：opentone-sidecar share [--subscribe 清单地址] [--import 配置地址] [配置文件 | -]

把音源订阅和 / 或模型配置做成一串配置码，对方复制后打开 OpenTone 即可导入。
  opentone-sidecar share models.env                               只配模型
  opentone-sidecar share --subscribe https://…/plugins.json       只配音源
  opentone-sidecar share --subscribe https://…/plugins.json models.env   两样一起
配置只从文件或标准输入（-）读，不接受写在命令行上（会留在 shell 历史里）。
`

// Main runs the command and returns the exit status.
func Main(args []string) int { return run(args, os.Stdin, os.Stdout, os.Stderr) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(f string, a ...any) int {
		fmt.Fprintf(stderr, f+"\n", a...)
		return 2
	}
	var b setup.Bundle
	file := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprint(stdout, usage)
			return 0
		case a == "--subscribe" || a == "--import":
			i++
			if i >= len(args) {
				return fail("%s 后面要跟一个 https 地址", a)
			}
			u, err := url.Parse(strings.TrimSpace(args[i]))
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
				return fail("%s 后面要跟一个 https 地址", a)
			}
			if a == "--subscribe" {
				b.Subscribe = u.String()
			} else {
				b.Import = u.String()
			}
		case (strings.HasPrefix(a, "-") && a != "-") || file != "":
			return fail("不认识的参数：%s\n\n%s", a, usage)
		default:
			file = a
		}
	}
	if file != "" {
		in := stdin
		if file != "-" {
			f, err := os.Open(file)
			if err != nil {
				return fail("打不开 %s：%v", file, err)
			}
			defer f.Close()
			in = f
		}
		raw, err := io.ReadAll(io.LimitReader(in, setup.MaxInputBytes))
		if err != nil {
			return fail("读不了 %s：%v", file, err)
		}
		// what the app would not recognise is refused here, not at the friend's end
		if _, err := setup.Recognize(raw, ""); err != nil {
			return fail("%v", err)
		}
		if strings.HasPrefix(string(raw), "PK") {
			return fail("zip 放不进配置码：放到一个 https 地址上，用 --import")
		}
		b.Text = string(raw)
	}
	if b == (setup.Bundle{}) {
		return fail("%s", usage)
	}
	code, err := setup.SealCode(b)
	if err != nil {
		return fail("%v", err)
	}
	fmt.Fprintln(stderr, "配置码（整段发给对方，复制后打开 OpenTone）：")
	fmt.Fprintln(stdout, code)
	fmt.Fprintln(stderr, "\n同样内容的链接（放在网页上点一下就能打开）：")
	fmt.Fprintln(stdout, "opentone://setup?code="+code)
	fmt.Fprintln(stderr, "\n一眼看不出内容，但 OpenTone 是开源的，懂行的人能解开：里面的 Key 请用可以随时作废、有额度限制的。")
	return 0
}
