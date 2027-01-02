# AGENTS.md

项目用于整理和阅读本地图片目录、ZIP 和 EhViewer 下载的漫画，编辑元数据、标签和系列，向 Kavita 书库写入 CBZ。界面和项目文档以中文为主。AI 对话和分类建议暂缓。

## 决策与文档同步

- 需求或实现决策确定、变更时，及时在对应项目文档记录结论、原因和适用边界，替换已失效的说明。将待讨论的设想与已实现行为分开。
- 在同一项改动中同步更新受影响的文档。[README](README.md) 只介绍应用、安装与快速上手，开发内容只保留一个文档入口。详细操作、默认值和限制写入[操作手册](docs/operations.md)，实现流程、代码入口、验证和发布写入[开发文档](docs/development.md)，领域规则与关键取舍写入[领域文档](docs/agents/domain.md)。
- 交付前对照实际差异、界面文案和测试核对文档，确认相关说明一致、链接有效。

## 安装与验证

UCM 桌面端和 Viewer APK 按配套版本开发、审查和验收。新功能和缺陷修复可以要求两端一起升级。仅在用户明确要求时适配或验证新旧版本混用，默认不以跨版本兼容作为合并或发布条件。

从仓库根目录执行，依赖 Go 1.27+、Node.js 22 和 npm。按需查阅[构建环境](docs/development.md#本地构建与启动)、[工作库设置](docs/operations.md#新建工作库)和[启动验收](docs/development.md#在本地验证应用启动和工作库恢复)。

```sh
npm ci
npm run build
npm test
go test ./...
go vet ./...
```

- Go 在编译时嵌入 `frontend/dist/`，首次编译或修改前端后先执行 `npm run build`。在目标平台运行 `npm run package`，产物写入 `build/`。
- 在维护者 Mac 上签发 Viewer 试用版或打包带 Viewer 的桌面开发版前，先检查[本机签名密钥库](docs/development.md#本机签名密钥库)。缺失时按指引从私有备份恢复。
- 在根目录管理 Go 和 npm 依赖，同步维护 `go.mod`、`go.sum`、`package.json` 和 `package-lock.json`。请勿提交 `data/`、本地配置、凭据或构建产物。

## 代码入口

查已实现的扫描、标签、整理、系列、阅读、打包与恢复行为时，先看[开发速查](docs/development.md)。各节列出写入条件、例外和对应测试。

- `main.go` 注册 Wails 服务和任务事件。服务包路径与 `frontend/src/bridge.ts` 的绑定名称必须一致。`frontend/src/main.ts` 挂载主窗口 `Desktop.vue`（整理 `App.vue`、书架 `shelf/ShelfView.vue`）或独立阅读窗口 `ReaderWindow.vue`。书架查询与阅读会话见[桌面书架](docs/development/reading.md#桌面书架)。
- `internal/library/` 负责工作库、扫描、编辑、分组、标签、系列和打包流程。`internal/cbz/` 生成目标路径和 ComicInfo，核验已有包。`internal/safepath/` 保护路径边界。
- `internal/tasks/` 管理后台任务，`frontend/src/tasks.ts` 接收事件和快照。
- [工作库验收测试](acceptance/workflow_test.go)使用隔离的合成数据验证导入、整理、打包与备份恢复。设置 `EHV_TEST_LAUNCH=1` 后还会验证应用启动和重开。

## 入库约束

- 数据库升级前先备份并验证可恢复，只在副本上升级。按 `gid` 逐条核对升级前后的 `source_path` 与 `packed_path`，保留源漫画与目标 CBZ 的对应关系。测试只用隔离的临时目录，严禁写入真实数据。
- 所有已有源漫画目录及其内容永久只读，严禁增写、改名、修改或删除。唯一允许的新增是[手机 Viewer 同步 EhViewer](docs/agents/domain.md#逐本接收与临时空间)经电脑按批确认后，向该工作库已配置的 EhViewer 下载目录追加此前不存在且已校验的整本 GID 目录。手机原件和导出库始终只读。写入或清理前解析路径别名和符号链接，除上述整本追加外，拒绝与任一源目录相同或互相包含的目标目录。
- EhViewer 打包只读取作品目录顶层非隐藏普通文件，含附件，按自然顺序写入 CBZ。本地来源只收录已确认范围内的图片，跨目录时根层在前，再按目录和文件名自然排序，统一编号。不得打包未经确认的新图。两种来源均跳过原有的根级 `ComicInfo.xml`（忽略大小写），在 CBZ 根目录只生成一份新描述。
- 已入库须与当前路径和元数据一致。破坏一致性的编辑通过 `library.MarkStale` 回退到已整理，保留原 `packed_path`，等待用户重打。
- 现阶段可按需重新生成目标 CBZ，禁止覆盖其他作品。源目录缺失时可从旧 CBZ 重建，须保留唯一存本。新 CBZ 写入且数据库提交成功后才能清理旧件。
- 普通章节与范围均按字符串存储在 `manga_series.chapter`，例如 `1`、`2-3`。相关规则与验证入口见 [领域文档](docs/agents/domain.md)。

## Agent skills

### Issue tracker

新任务和规格使用 `ulleo/ucm` 的 GitHub Issues。详见 `docs/agents/issue-tracker.md`。

### Triage labels

使用五个默认分诊标签。详见 `docs/agents/triage-labels.md`。

### Domain docs

项目采用单一领域上下文。常用术语、入库规则和验证入口见 [领域文档](docs/agents/domain.md)。
