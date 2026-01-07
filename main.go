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
	"bufio"
	"github.com/docker/docker/api/types/container"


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


func RunJob(dockerClient *client.Client, ctx context.Context, imageName string) (string, error) {

	containerId, err := docker.RunContainer(dockerClient, ctx, imageName)

	if err != nil {
		return "", err
	}

	log.Printf("Container %s started, setting up log streaming...", containerId)
	go func() {
		log.Printf("Waiting for container %s to exit and streaming logs...", containerId)
		logs, err := dockerClient.ContainerLogs(ctx, containerId, container.LogsOptions{ShowStdout: true, ShowStderr: true, Follow: true})
		if err != nil {
			log.Printf("Failed to get logs for container %s: %v", containerId, err)
		} else {
			go func() {
				defer logs.Close()
				scanner := bufio.NewScanner(logs)
				for scanner.Scan() {
					log.Printf("container %s: %s", containerId, scanner.Text())
				}
				if err := scanner.Err(); err != nil {
					log.Printf("Error reading logs for container %s: %v", containerId, err)
				}
			}()
		}
		statusCh, errCh := dockerClient.ContainerWait(ctx, containerId, "")
		select {
		case err := <-errCh:
			if err != nil {
				log.Printf("Error while waiting for container %s: %v", containerId, err)
			}
		case status := <-statusCh:
			log.Printf("Container %s exited with status code: %d", containerId, status.StatusCode)
		}
	}()

	return containerId, nil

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
		
		containerId, err := RunJob(dockerCli, ctx, "alpino:latest")

		if err != nil {
			log.Printf("Failed to run container: %v", err)
			http.Error(w, "Failed to run container", http.StatusInternalServerError)
			return
		}

		log.Printf("Container started with ID: %s", containerId)
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(fmt.Sprintf("Container started with ID: %s", containerId)))
		return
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
			containerId, err := RunJob(dockerCli, ctx, "alpino:latest")
			if err != nil {
				log.Printf("Failed to run container: %v", err)
				return
			}
			log.Printf("Scheduled task started with ID: %s", containerId)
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

	mux.HandleFunc("/build", func(w http.ResponseWriter, r *http.Request) {
		buildContext, err := docker.TarDirectory("test")
		if err != nil {
			http.Error(w, "Failed to create build context", http.StatusInternalServerError)
			return
		}
		defer buildContext.Close()

		if err := docker.BuildImage(dockerCli, ctx, buildContext, "alpino:latest"); err != nil {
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
