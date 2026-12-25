package market

// Instrument is one ISS board listing, not a series-normalized contract.
// Missing numeric fields are distinct from a published zero.
type Instrument struct {
	Key, Segment, Board, Code, Name, Asset, Expiry, Kind, Title                   string
	FirstDay, Date, Clock, Stamp, Basis, IMTime                                   string
	Price, Change, Volume, Interest, Step, Tick, Lot, Margin, Funding, Settlement *float64
}

type Snapshot struct {
	Segment, Received, Day string
	Archive                bool
	Items                  []Instrument
}

type Observation struct {
	Day                                                                         string
	Price, Volume, Funding, Interest, OpenValue, DailyStep, DailyTick, DailyLot *float64
}

type Operation struct {
	Key, Day string
	Lots     int
	Price    float64
}
type Register struct {
	Version    int64
	Operations []Operation
	Stars      []string
	Cash       float64
}
