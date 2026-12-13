terraform {
  required_providers {
    airport = {
      source = "regulad/airport"
    }
  }
}

# The password is read from AIRPORT_PASSWORD.
provider "airport" {
  host = "airport-extreme.local"
}
