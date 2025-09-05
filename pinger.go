package main

import (
	"encoding/json"
	"html/template"
    "io"
    "net/http"
    "sync"
	"log"
	"os"
	"os/exec"
	"runtime"
	"time"
)

type Config struct {
	IntervalSeconds int      `json:"interval_seconds"`
	Hosts           []string `json:"hosts"`
}

// --- ส่วนที่เพิ่มเข้ามา ---
// 1. Struct สำหรับเก็บสถานะของแต่ละ Host
type HostStatus struct {
    Hostname      string
    Status        string // "UP" หรือ "DOWN"
    LastChecked   string // เวลาที่ตรวจสอบล่าสุด
}

type DashboardData struct {
    Statuses      []HostStatus
    LastRefreshed string
}

// 2. Map สำหรับเก็บสถานะของทุก Host (Key คือ Hostname)
// เราใช้ map นี้เป็น "State" กลางของแอปพลิเคชัน
var statusMap = make(map[string]HostStatus)

// 3. Mutex สำหรับป้องกันการเข้าถึง statusMap พร้อมกัน
var mutex = &sync.RWMutex{}
// --- สิ้นสุดส่วนที่เพิ่มเข้ามา --
var logger *log.Logger

// สร้างฟังก์ชันสำหรับ Ping โดยเฉพาะเพื่อให้โค้ดสะอาดขึ้น
func checkHost(hostname string) {
	// เลือก argument ของคำสั่ง ping ตามระบบปฏิบัติการ
	pingArg := "-n"
	if runtime.GOOS != "windows" {
		pingArg = "-c"
	}

	cmd := exec.Command("ping", pingArg, "1", hostname)
	err := cmd.Run()

	// ---- ส่วนที่เพิ่มเข้ามา ----
	// 1. ดึงเวลาปัจจุบัน
	// ---- ส่วนที่เปลี่ยน ----
	// เปลี่ยนจากการใช้ fmt.Printf มาใช้ logger.Printf
	timestamp := time.Now().Format("2006-01-02 15:04:05")

    var currentStatus string
    if err != nil {
        currentStatus = "DOWN"
        logger.Printf("[%s] [%s] ไม่สามารถเข้าถึงได้ (DOWN)\n", timestamp, hostname)
    } else {
        currentStatus = "UP"
        logger.Printf("[%s] [%s] สามารถเข้าถึงได้ (UP)\n", timestamp, hostname)
    }

	// --- ส่วนที่เพิ่มเข้ามา ---
    // เขียนข้อมูลลง Map โดยใช้ Mutex เพื่อความปลอดภัย
    mutex.Lock() // ล็อกเพื่อป้องกันการเขียนพร้อมกัน
    statusMap[hostname] = HostStatus{
        Hostname:    hostname,
        Status:      currentStatus,
        LastChecked: timestamp,
    }
    mutex.Unlock() // ปลดล็อกเมื่อเขียนเสร็จ
    // --- สิ้นสุดส่วนที่เพิ่มเข้ามา ---
}

func main() {
	// บรรทัดที่ 46 (โดยประมาณ)
	logFile, err := os.OpenFile("monitoring.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0666)
    if err != nil {
        log.Fatal(err)
    }
    
    // ---- ส่วนที่เปลี่ยน ----
    // สร้าง writer ที่จะเขียนออกทั้ง os.Stdout (หน้าจอ) และ logFile (ไฟล์)
    multiWriter := io.MultiWriter(os.Stdout, logFile)
    logger = log.New(multiWriter, "", 0)
    // -----------------------

	// ---- ส่วนที่เปลี่ยน ----
	// 2. อ่านและ Parse ไฟล์ config.json
	var config Config
	configFile, err := os.ReadFile("config.json")
	if err != nil {
		logger.Fatal("ไม่สามารถอ่านไฟล์ config.json ได้:", err)
	}
	err = json.Unmarshal(configFile, &config)
	if err != nil {
		logger.Fatal("รูปแบบข้อมูลใน config.json ไม่ถูกต้อง:", err)
	}
	// -----------------------

	// --- ส่วนที่เพิ่มเข้ามา ---
    // 1. ลงทะเบียน handler ให้จัดการกับ URL path "/"
    http.HandleFunc("/", dashboardHandler)

    // 2. สั่งให้ Web Server เริ่มทำงานเบื้องหลัง (ใน Goroutine)
    // เพื่อไม่ให้มันขัดขวางการทำงานของ Ticker ที่จะเริ่มต่อจากนี้
    logger.Println("Starting web server on http://localhost:8080")
    go func() {
        if err := http.ListenAndServe(":8080", nil); err != nil {
            logger.Fatal("Web server failed:", err)
        }
    }()
    // --- สิ้นสุดส่วนที่เพิ่มเข้ามา ---

	// 3. ใช้ค่าที่อ่านได้จากไฟล์ config
	ticker := time.NewTicker(time.Duration(config.IntervalSeconds) * time.Second)
	defer ticker.Stop()

	logger.Printf("เริ่มต้นการตรวจสอบ (ทุกๆ %d วินาที)...\n", config.IntervalSeconds)

	for _, hostname := range config.Hosts {
		go checkHost(hostname)
	}

	for range ticker.C {
		logger.Println("--- เริ่มรอบการตรวจสอบใหม่ ---")
		for _, hostname := range config.Hosts {
			go checkHost(hostname)
		}
	}
}

// --- ส่วนที่เพิ่มเข้ามา ---
func dashboardHandler(w http.ResponseWriter, r *http.Request) {
    // เตรียมข้อมูลที่จะส่งไปให้ Template
    var statuses []HostStatus

    // อ่านข้อมูลจาก Map โดยใช้ RLock (Read Lock)
    mutex.RLock() // ล็อกเพื่อป้องกันการอ่าน-เขียนพร้อมกัน
    for _, hostStatus := range statusMap {
        statuses = append(statuses, hostStatus)
    }
    mutex.RUnlock() // ปลดล็อกเมื่ออ่านเสร็จ

	// 1. สร้าง "กล่อง" ข้อมูลขึ้นมา
    data := DashboardData{
        Statuses:      statuses,
        LastRefreshed: time.Now().Format("2006-01-02 15:04:05"),
    }

    // สร้าง Template HTML
    tmpl, err := template.New("dashboard").Parse(dashboardTemplate)
    if err != nil {
        http.Error(w, err.Error(), http.StatusInternalServerError)
        return
    }

	// 2. ส่ง "กล่อง" ข้อมูล (data) ทั้งหมดไปให้ Template
    err = tmpl.Execute(w, data)
    if err != nil {
        http.Error(w, err.Error(), http.StatusInternalServerError)
    }
}

// สร้างตัวแปรเก็บโค้ด HTML Template
const dashboardTemplate = `
<!DOCTYPE html>
<html>
<head>
    <title>Go Monitoring Dashboard</title>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    
    <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/@picocss/pico@2/css/pico.min.css"/>
    
    <link rel="stylesheet" href="https://cdnjs.cloudflare.com/ajax/libs/font-awesome/6.5.2/css/all.min.css">
    
    <meta http-equiv="refresh" content="10">
    <style>
        body { padding: 2rem; }
        .status-up { color: var(--pico-color-green-500); }
        .status-down { color: var(--pico-color-red-500); }
        i { margin-right: 0.5rem; }
    </style>
</head>
<body>
    <main class="container">
        <hgroup>
            <h1><i class="fa-solid fa-server"></i> Go Monitoring Dashboard</h1>
            <h2>สถานะล่าสุด ณ เวลา: {{.LastRefreshed}}</h2>
        </hgroup>
        <div class="overflow-auto">
            <table>
                <thead>
                    <tr>
                        <th scope="col">Hostname</th>
                        <th scope="col">Status</th>
                        <th scope="col">Last Checked</th>
                    </tr>
                </thead>
                <tbody>
                    {{range .Statuses}}
                    <tr>
                        <td><strong>{{.Hostname}}</strong></td>
                        {{if eq .Status "UP"}}
                            <td class="status-up"><i class="fa-solid fa-circle-check"></i>{{.Status}}</td>
                        {{else}}
                            <td class="status-down"><i class="fa-solid fa-circle-xmark"></i>{{.Status}}</td>
                        {{end}}
                        <td>{{.LastChecked}}</td>
                    </tr>
                    {{end}}
                </tbody>
            </table>
        </div>
    </main>
</body>
</html>
`