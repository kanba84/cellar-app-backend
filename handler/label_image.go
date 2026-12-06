package handler

import (
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

func (h *Handler) GetWineLabelImage(c *gin.Context) {
	path, contentType, err := h.Service.GetRegisteredWineLabelImage(c.Param("imageID"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "label image not found"})
		return
	}
	c.Header("Content-Type", contentType)
	c.File(path)
}

func (h *Handler) UploadLabelImage(c *gin.Context) {
	file, err := c.FormFile("image")
	if err != nil {
		log.Printf("UploadLabelImage form file error: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to get image from form data"})
		return
	}
	// 即時レスポンス用のURLを生成
	outputFileName := fmt.Sprintf("thumb_%s", file.Filename)
	url := fmt.Sprintf("https://cellar-app.local/labels/%s", outputFileName)

	// 先にレスポンスを返す
	c.JSON(http.StatusAccepted, gin.H{
		"thumb_url": url,
		"message":   "thumbnail processing started",
	})

	// 非同期で処理を実行
	go func() {
		if err := h.Service.UploadLabelImage(file, outputFileName); err != nil {
			log.Printf("UploadLabelImage error: %v", err)
		}
	}()
}
