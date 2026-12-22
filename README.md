# np · 分类命令管理器

纯 CLI 命令管理器：按目录分类管理常用命令，`n` 执行、`p` 只读打印，带本地语义搜索（不调模型）。

## 安装

```bash
go build -o np ./cmd/np
sudo ./np install          # 装到 /usr/local/bin，生成 np / n / p 三个真命令
```

装好后终端直接敲 `n`（执行）或 `p`（只读打印）——不是别名，无需改任何 shell 配置。
可用 `np install --prefix /你的/目录` 指定安装目录，`np uninstall` 卸载。

## 说明书

**唯一一份完整说明书在程序里**，终端执行：

```bash
p --help      # 或 n --help / np --help
```

涵盖双模式、操作键、双控制体系、语义搜索用法、命令文件格式、数据/日志路径等全部内容。

## 数据

- 命令库：`~/.np/`（环境变量 `NP_ROOT` 可覆盖）
- 日志：`~/.np/logs/`（按天 txt，超 1MB 自动分片）
- 索引：`~/.np/.np/np.db`（纯加速缓存，可删可重建，文本才是真源）

## 命令文件格式

`.txt` / `.md` 均可，空行分段，首行必须是 `#标签|描述`（不执行），第二行起才是命令：

```text
#端口|查看监听端口
ss -tulnp

#重启网卡|多行一次执行
sudo ip link set eth0 down
sleep 1
sudo ip link set eth0 up
```

执行时终端只收到纯命令，绝不会把 `#标签|描述` 当命令执行。
