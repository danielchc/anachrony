package dto

import "time"

type Schedule struct {
	ID             uint64 `gorm:"primaryKey"`
	Name           string `gorm:"not null"`
	CronExpression string `gorm:"not null"`
	CreatedAt      time.Time
}
