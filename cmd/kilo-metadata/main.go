// kilo-metadata 用于生成或校验可部署在任意个人 HTTPS 静态站点（含 GitHub Pages）的
// Kilo Code OAuth 2.1 客户端元数据 JSON 文件。
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ZhaoJun233/sidexis/internal/ingestion/subscription"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kilo-metadata", flag.ContinueOnError)
	fs.SetOutput(stderr)

	clientID := fs.String("client-id", "", "计划托管静态元数据 JSON 的完整 HTTPS URL（例如 https://example.com/.well-known/sidexis-kilo-client.json）")
	clientURI := fs.String("client-uri", subscription.DefaultKiloClientURI, "可选：客户端主页 HTTPS URL")
	outPath := fs.String("out", "", "可选：输出文件路径，留空时打印到标准输出")
	validatePath := fs.String("validate", "", "校验已有元数据 JSON 文件并退出")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *validatePath != "" {
		raw, err := os.ReadFile(*validatePath)
		if err != nil {
			fmt.Fprintf(stderr, "读取元数据文件失败: %v\n", err)
			return 1
		}
		doc, err := subscription.ParseAndValidateKiloClientMetadata(raw)
		if err != nil {
			fmt.Fprintf(stderr, "元数据校验失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "校验通过: %s\n", doc.ClientID)
		return 0
	}

	if *clientID == "" {
		fmt.Fprintln(stderr, "请提供 -client-id <HTTPS URL> 或 -validate <文件路径>")
		return 2
	}

	doc, err := subscription.BuildKiloClientMetadata(*clientID, *clientURI)
	if err != nil {
		fmt.Fprintf(stderr, "生成元数据失败: %v\n", err)
		return 1
	}
	payload, err := subscription.MarshalKiloClientMetadata(doc)
	if err != nil {
		fmt.Fprintf(stderr, "序列化元数据失败: %v\n", err)
		return 1
	}

	if *outPath != "" {
		if err := os.WriteFile(*outPath, payload, 0o644); err != nil {
			fmt.Fprintf(stderr, "写入文件失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "已写入静态客户端元数据: %s\n", *outPath)
		return 0
	}

	_, _ = stdout.Write(payload)
	return 0
}
