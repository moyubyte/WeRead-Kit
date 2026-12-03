package web

import "net/http"

// Version 是编译进二进制的版本号,由 /api/version 下发给前端显示。
//
// 这里不查询线上是否有新版本:本项目只发布容器镜像,不发布 GitHub Release,
// 远端版本检查只会拿到与本项目无关的版本号并提示下载不到的更新,因此关闭。
const Version = "0.6.0"

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"current_version": Version})
}
