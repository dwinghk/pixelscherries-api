package identity

const (
	RefreshCookieName = "refresh_token"
	RefreshCookiePath = "/api/v1/auth"
)

type UserResponse struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Email        string  `json:"email"`
	Role         string  `json:"role"`
	Status       string  `json:"status"`
	BusinessID   *string `json:"business_id"`
	BusinessName *string `json:"business_name"`
	StaffID      *string `json:"staff_id"`
}

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

type AuthResponse struct {
	AccessToken string       `json:"access_token"`
	TokenType   string       `json:"token_type"`
	ExpiresIn   int          `json:"expires_in"`
	User        UserResponse `json:"user"`
}

type MeResponse struct {
	User UserResponse `json:"user"`
}

// UserToResponse maps the domain user to the public DTO. It never includes the
// password hash.
func UserToResponse(user User) UserResponse {
	response := UserResponse{
		ID:     user.ID.String(),
		Name:   user.Name,
		Email:  user.Email,
		Role:   string(user.Role),
		Status: user.Status,
	}
	if user.BusinessID != nil {
		value := user.BusinessID.String()
		response.BusinessID = &value
	}
	if user.BusinessName != nil {
		value := *user.BusinessName
		response.BusinessName = &value
	}
	if user.StaffID != nil {
		value := user.StaffID.String()
		response.StaffID = &value
	}
	return response
}
