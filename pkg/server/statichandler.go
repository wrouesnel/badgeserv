package server

import (
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"go.withmatt.com/httpheaders"
)

// Static serves the files of root, by their request path, as mimeType. Paths
// which aren't valid fs.FS paths, such as those with "..", and directories
// aren't found.
func Static(root fs.FS, mimeType string) echo.HandlerFunc {
	return func(c echo.Context) error {
		content, err := fs.ReadFile(root, strings.TrimPrefix(c.Request().URL.Path, "/"))
		if err != nil {
			return c.HTML(http.StatusNotFound, "Not Found")
		}
		c.Response().Header().Set(httpheaders.ContentLength, strconv.Itoa(len(content)))
		return c.Blob(http.StatusOK, mimeType, content)
	}
}
