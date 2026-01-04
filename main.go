package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"chenel.xyz/anachrony/internal/db"
	"chenel.xyz/anachrony/internal/docker"
	"chenel.xyz/anachrony/internal/dto"
	"chenel.xyz/anachrony/internal/scheduler"
	"gorm.io/gorm"

	"github.com/docker/docker/client"
)

// CONSTANTS
const PORT = 3233

func addSchedules(sched *scheduler.Scheduler, db *gorm.DB, dockerCli *client.Client, ctx context.Context) {
	var schedules []dto.Schedule
	db.Find(&schedules)
	for _, schedule := range schedules {
		err := sched.AddSchedule(schedule.Name, schedule.CronExpression, func() {
			log.Printf("Executing scheduled task: %s", schedule.Name)
			containerId, err := docker.RunContainer(dockerCli, ctx, "nginx:latest")
			if err != nil {
				log.Printf("Failed to run container: %v", err)
				return
			}
			log.Printf("Container started with ID: %s", containerId)
		})
		if err != nil {
			log.Printf("Failed to add schedule: %v", err)
		}
	}
}

// Request struct for the schedule endpoint
type ScheduleRequest struct {
	Name string `json:"name"`
	Cron string `json:"cron"`
}

func main() {
	ctx := context.Background()

	dockerCli, err := client.NewClientWithOpts(
		client.WithHost("tcp://192.168.10.30:2375"),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Initialize Scheduler
	sched := scheduler.New()
	mux := http.NewServeMux()

	db, err := db.NewSQLiteDBProvider("anachrony.db")
	if err != nil {
		log.Fatal(err)
	}

	addSchedules(sched, db, dockerCli, ctx)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("anachrony server is running"))
	})

	mux.HandleFunc("/run", func(w http.ResponseWriter, r *http.Request) {

		containerId, err := docker.RunContainer(dockerCli, ctx, "nginx:latest")

		if err != nil {
			http.Error(w, "Failed to run container", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(fmt.Sprintf("Container started with ID: %s", containerId)))
	})

	mux.HandleFunc("/schedule", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req ScheduleRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if req.Cron == "" {
			http.Error(w, "Cron expression is required", http.StatusBadRequest)
			return
		}
		if req.Name == "" {
			http.Error(w, "Name is required", http.StatusBadRequest)
			return
		}

		err := sched.AddSchedule(req.Name, req.Cron, func() {
			log.Printf("Executing scheduled task: %s", req.Name)
			// Example: triggering the docker container
			containerId, err := docker.RunContainer(dockerCli, ctx, "nginx:latest")
			if err != nil {
				log.Printf("Failed to run container: %v", err)
				return
			}
			log.Printf("Container started with ID: %s", containerId)
		})

		db.Create(&dto.Schedule{
			Name:           req.Name,
			CronExpression: req.Cron,
		})

		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to schedule task: %v", err), http.StatusConflict)
			return
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(fmt.Sprintf("Task '%s' scheduled with cron '%s'", req.Name, req.Cron)))
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		buildContext, err := docker.TarDirectory("test")
		if err != nil {
			http.Error(w, "Failed to create build context", http.StatusInternalServerError)
			return
		}
		defer buildContext.Close()

		if err := docker.BuildImage(dockerCli, ctx, buildContext, "myapp1:latest"); err != nil {
			http.Error(w, "Failed to build image", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", PORT),
		Handler:      loggingMiddleware(mux),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)

	go func() {
		log.Printf("anachrony starting on port http://localhost:%d", PORT)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("ListenAndServe failed: %v", err)
		}
	}()

	<-stop
	log.Println("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exited gracefully")
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start))
	})
}
