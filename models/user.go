package models

type RegisterUser struct {
	Name    string `json:"name" binding:"required,max=60"`
	PhoneNo string `json:"phone_no" binding:"required,len=10,numeric"`
	// Mirrors the 6-16 range the signup form enforces client-side; without
	// it the API happily accepted a one-character password.
	Password string `json:"password" binding:"required,min=6,max=72"`
}

type LoginUser struct {
	PhoneNo  string `json:"phone_no" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type User struct {
	ID       string `db:"id" json:"id"`
	Name     string `db:"name" json:"name"`
	PhoneNo  string `db:"phone_no" json:"phone_no"`
	Password string `db:"password" json:"-"`
}

type UpdateProfile struct {
	Name         string  `db:"name" json:"name" binding:"omitempty,max=60"`
	PhoneNo      string  `db:"phone_no" json:"phone_no" binding:"omitempty,len=10,numeric"`
	BattingStyle *string `db:"batting_style" json:"batting_style"`
	BowlingStyle *string `db:"bowling_style" json:"bowling_style"`
}

// ResetPassword backs the currently-unauthenticated reset endpoint. See the
// SECURITY note on its route in server/user.go.
type ResetPassword struct {
	PhoneNo  string `json:"phone_no" binding:"required,len=10,numeric"`
	Password string `json:"password" binding:"required,min=6,max=72"`
}

type Session struct {
	ID     string `db:"id" json:"id"`
	UserID string `db:"user_id" json:"user_id"`
}
