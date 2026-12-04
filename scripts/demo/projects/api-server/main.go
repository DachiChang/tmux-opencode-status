package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Store struct {
	mu     sync.Mutex
	nextID int
	users  map[int]User
}

func NewStore() *Store { return &Store{nextID: 1, users: map[int]User{}} }

func (s *Store) Create(u User) User {
	s.mu.Lock()
	defer s.mu.Unlock()
	u.ID = s.nextID
	s.nextID++
	s.users[u.ID] = u
	return u
}

func (s *Store) Get(id int) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	return u, ok
}

func usersHandler(s *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var u User
			if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(s.Create(u))
		case http.MethodGet:
			id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/users/"))
			if err != nil {
				http.Error(w, "bad id", http.StatusBadRequest)
				return
			}
			u, ok := s.Get(id)
			if !ok {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(u)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

func main() {
	s := NewStore()
	http.HandleFunc("/users", usersHandler(s))
	http.HandleFunc("/users/", usersHandler(s))
	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
