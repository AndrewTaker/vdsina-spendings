package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/wcharczuk/go-chart/v2"
)

type StatResponse struct {
	Status    string `json:"status"`
	StatusMsg string `json:"status_msg"`
	Data      []Data `json:"data"`
}

type Data struct {
	Dt   string `json:"dt"`
	Stat Stat   `json:"stat"`
}

type Stat struct {
	CPU        float64 `json:"cpu"`
	DiskReads  int     `json:"disk_reads"`
	DiskWrites int     `json:"disk_writes"`
	LnetRX     int     `json:"lnet_rx"`
	LnetTX     int     `json:"lnet_tx"`
	VnetRX     int     `json:"vnet_rx"`
	VnetTX     int     `json:"vnet_tx"`
}

type BotStats struct {
	SpentToday float64
	SpentTotal float64
	Percentage float64
}

func main() {
	apiToken := os.Getenv("API_TOKEN")
	serverID := os.Getenv("SERVER_ID")
	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	chatID := os.Getenv("TELEGRAM_CHAT_ID")

	if apiToken == "" {
		log.Fatal("provide api token for vdsina")
	}
	if serverID == "" {
		log.Fatal("provide server id")
	}
	if botToken == "" {
		log.Fatal("provide bot token")
	}
	if chatID == "" {
		log.Fatal("provide chat id")
	}

	client := &http.Client{}

	stats, err := getStats(client, apiToken, serverID, false)
	if err != nil {
		log.Fatal("get stats err", err)
	}

	botStats := createStats(stats)
	xs, ys := createTodayTimeSeries(stats)

	img, err := createTelegramReport(xs, ys, botStats)
	if err != nil {
		log.Fatal("create telegram report err", err)
	}

	err = sendTelegramPhoto(botToken, chatID, img)
	if err != nil {
		log.Fatal("failed to send to Telegram:", err)
	}

}

func createStats(stats *StatResponse) BotStats {
	gib := math.Pow(1024, 3)
	tib := math.Pow(1024, 4)

	now := time.Now()
	currentYear, currentMonth, _ := now.Date()
	todayStr := now.Format("2006-01-02")

	var total, today float64
	for _, data := range stats.Data {
		dateStr := strings.Split(data.Dt, " ")[0]

		t, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			continue // Skip malformed dates
		}
		y, m, _ := t.Date()

		if y == currentYear && m == currentMonth {
			total += float64(data.Stat.VnetRX)
			total += float64(data.Stat.VnetTX)
		}

		if dateStr == todayStr {
			today += float64(data.Stat.VnetRX)
			today += float64(data.Stat.VnetTX)
		}
	}

	return BotStats{
		SpentToday: today / gib,
		SpentTotal: total / gib,
		Percentage: (total / tib) * 100,
	}
}

func getStats(client *http.Client, apiToken, serverID string, onlyToday bool) (*StatResponse, error) {
	var url string

	if onlyToday {
		today := time.Now().Format("2006-01-02")
		url = fmt.Sprintf("https://userapi.vdsina.com/v1/server.stat/%s?from=%s&to=%s", serverID, today, today)
	} else {
		url = fmt.Sprintf("https://userapi.vdsina.com/v1/server.stat/%s", serverID)
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", apiToken))

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	var stats StatResponse
	if err := json.NewDecoder(res.Body).Decode(&stats); err != nil {
		b, _ := io.ReadAll(res.Body)
		log.Println(string(b))
		return nil, err
	}

	return &stats, nil
}

func createTelegramReport(x, y []float64, botStats BotStats) ([]byte, error) {
	today := time.Now().Format("02.01.2006")
	graph := chart.Chart{
		Title: fmt.Sprintf("Consumed today %s: %.2f GiB (Consumed total: %.2f%% of 1TiB)", today, botStats.SpentToday, botStats.Percentage),
		Background: chart.Style{
			Padding: chart.Box{Top: 50, Left: 20, Right: 20, Bottom: 20},
		},
		XAxis: chart.XAxis{
			Name: "Hour of Day",
			ValueFormatter: func(v any) string {
				return fmt.Sprintf("%02.0f:00", v.(float64))
			},
		},
		YAxis: chart.YAxis{
			Name: "Traffic (GiB)",
		},
		Series: []chart.Series{
			chart.ContinuousSeries{
				Style: chart.Style{
					StrokeColor: chart.GetDefaultColor(0),
					FillColor:   chart.GetDefaultColor(0).WithAlpha(64),
				},
				XValues: x,
				YValues: y,
			},
		},
	}

	var buf bytes.Buffer
	if err := graph.Render(chart.PNG, &buf); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func createTodayTimeSeries(stats *StatResponse) (x []float64, y []float64) {
	todayStr := time.Now().Format("2006-01-02")
	gib := math.Pow(1024, 3)

	for _, data := range stats.Data {
		if len(data.Dt) >= 10 && data.Dt[:10] == todayStr {
			t, err := time.Parse("2006-01-02 15:04:05", data.Dt)
			if err != nil {
				continue
			}

			hour := float64(t.Hour()) + float64(t.Minute())/60.0
			traffic := float64(data.Stat.VnetRX+data.Stat.VnetTX) / gib

			x = append(x, hour)
			y = append(y, traffic)
		}
	}
	return
}

func sendTelegramPhoto(botToken, chatID string, photoBytes []byte) error {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendPhoto", botToken)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	_ = writer.WriteField("chat_id", chatID)
	_ = writer.WriteField("caption", "Server usage update")

	part, err := writer.CreateFormFile("photo", "report.png")
	if err != nil {
		return err
	}
	part.Write(photoBytes)
	writer.Close()

	req, err := http.NewRequest("POST", url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram api error: %s", resp.Status)
	}

	return nil
}
