package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"time"

	"gonum.org/v1/gonum/stat/distuv"
)

type IterationMethod int

const (
	Increment IterationMethod = iota
	Random
	AddTo
)

type ValueRange struct {
	Lower     float64
	Upper     float64
	Delta     float64
	Method    IterationMethod
	Value     float64
	iteration int
	linked    *ValueRange
}

func (v *ValueRange) Perturb(iteration int) {
	rnd := func(l float64, u float64, d float64) float64 {
		if d == 0.0 {
			return l
		}
		n := int((u + d - l) / d)
		i := rand.Intn(n)
		return l + float64(i)*d
	}
	if iteration > v.iteration {
		v.iteration = iteration
		switch v.Method {
		case Increment:
			v.Value += v.Delta
		case Random:
			v.Value = rnd(v.Lower, v.Upper, v.Delta)
		case AddTo:
			if v.linked == nil {
				log.Fatal("No linked ValueRange with AddTo method")
			}
			v.linked.Perturb(iteration)
			v.Value = rnd(v.linked.Value, v.Upper, v.Delta)
		}
	}
}

func NewValueRange(lower float64, upper float64, delta float64, method IterationMethod, linked *ValueRange) ValueRange {
	setValue := func() float64 {
		switch method {
		case Increment:
			return lower - delta
		default:
			return 0.0
		}
	}
	return ValueRange{
		lower, upper, delta, method, setValue(), -1, linked,
	}
}

type AgentState byte

type AgentStateDescriptor struct {
	State AgentState
	Desc  string
}

func (s AgentState) MarshalJSON() ([]byte, error) {
	return json.Marshal(string(s))
}

var AgentStateNames = []AgentStateDescriptor{
	{'S', "Susceptible"},
	{'E', "Exposed"},
	{'I', "Infectious"},
	{'R', "Recovered"},
	{'V', "Vaccinated"},
	{'D', "Dead"},
}

var AgentStateNamesMap = func() map[AgentState]string {
	result := map[AgentState]string{}
	for _, entry := range AgentStateNames {
		result[entry.State] = entry.Desc
	}
	return result
}()

func (state AgentState) String() string {
	return AgentStateNamesMap[state]
}

type TransitionMethod int

const (
	Standard TransitionMethod = iota
	Exposure
)

type Transition struct {
	From   AgentState
	To     AgentState
	Prob   []*ValueRange
	Method TransitionMethod
}

const year = 365.25

func DefaultTransitions() []Transition {
	def := func(f AgentState, t AgentState, p *ValueRange) Transition {
		return Transition{f, t, []*ValueRange{p}, Standard}
	}
	s_e := NewValueRange(0, 100, 1.0, Random, nil)
	deathRisk := NewValueRange(1.0/(90.0*year), 1.0/(45.0*year), 1.0/year, Random, nil)
	s_v := NewValueRange(0.0, 1.0/(0.5*year), 0.000027, Random, nil)
	e_i := NewValueRange(0.01, 1.0, 0.001, Random, nil)
	i_r := NewValueRange(0.01, 1.0, 0.001, Random, nil)
	i_d := NewValueRange(deathRisk.Lower, 1.0, 0.001, AddTo, &deathRisk)
	r_s := NewValueRange(0.0, 1.0, 0.001, Random, nil)

	return []Transition{
		{'S', 'E', []*ValueRange{&s_e}, Exposure},
		def('S', 'V', &s_v),
		def('S', 'D', &deathRisk),
		def('E', 'I', &e_i),
		def('E', 'D', &deathRisk),
		def('I', 'R', &i_r),
		def('I', 'D', &i_d),
		def('R', 'S', &r_s),
		def('R', 'D', &deathRisk),
		def('R', 'V', &s_v),
		def('V', 'S', &r_s),
		def('V', 'D', &deathRisk),
	}
}

func SetTransitions(transitions []Transition) []Transition {
	var result []Transition
	for _, transition := range transitions {
		result = append(result,
			Transition{transition.From, transition.To, transition.Prob, transition.Method})
	}
	return result
}

func setInitialExposuresProb(agents []Agent, prob float64) {
	for i := range len(agents) {
		if rand.Float64() < prob {
			agents[i].state = 'E'
		}
	}
}

func setInitialExposuresAbsolute(agents []Agent, numExposures int) {
	indices := randomisedLivingIndices(agents)
	for i := 0; i < len(indices) && i < numExposures; i++ {
		agents[indices[i]].state = 'E'
	}
}

type ExposureMethod int

const (
	Beta ExposureMethod = iota
	Uniform
)

type InitialValue int

const (
	Prob InitialValue = iota
	Absolute
)

type EventType func(*Simulation)

type Parameters struct {
	Created                         string
	SimId                           int
	ParmId                          int
	Simulations                     int
	Runs                            int
	Description                     string
	ParmsOutputFilename             string
	SimsOutputFilename              string
	NumAgents                       int
	Iterations                      int
	InitialPopulationExposureMethod InitialValue
	InitialExposureProb             float64
	InitialExposures                int
	ExposureEventMethod             ExposureMethod
	S_E_contactsRiskAlpha           ValueRange
	S_E_contactsRiskBeta            ValueRange
	S_E_contactRiskUniform          ValueRange
	Transitions                     []Transition
	ReportEvery                     int
	BeforeEvents                    []string
	DuringEvents                    []string
	AfterEvents                     []string
	outputParmsFile                 *os.File
	outputSimsFile                  *os.File
}

// Sets the default values for the parameters
func NewParameters() Parameters {
	created := strconv.FormatInt(time.Now().UnixNano(), 16)
	return Parameters{
		Created:                         created,
		SimId:                           0,
		ParmId:                          0,
		Runs:                            10,
		Description:                     "Default",
		ParmsOutputFilename:             "parameters-" + created + ".json",
		SimsOutputFilename:              "sim-" + created + ".csv",
		Simulations:                     10,
		NumAgents:                       10000,
		Iterations:                      365 * 20,
		InitialPopulationExposureMethod: Prob,
		InitialExposureProb:             0.02,
		InitialExposures:                200,
		ExposureEventMethod:             Uniform,
		S_E_contactsRiskAlpha:           NewValueRange(2.0, 2.0, 0.0, Increment, nil),
		S_E_contactsRiskBeta:            NewValueRange(1000.0, 1000.0, 0.0, Increment, nil),
		S_E_contactRiskUniform:          NewValueRange(0.01, 1.0, 0.01, Random, nil),
		Transitions:                     SetTransitions(DefaultTransitions()),
		ReportEvery:                     100,
		BeforeEvents: []string{
			"reportStats",
		},
		DuringEvents: []string{
			"transitions",
			"reportStatsByIteration",
		},
		AfterEvents: []string{
			"reportStats",
		},
	}
}

func (p Parameters) Output() {
	output, err := json.MarshalIndent(p, "", "    ")
	if err != nil {
		log.Fatal(err)
	}
	_, err = fmt.Fprint(p.outputParmsFile, string(output))
	if err != nil {
		log.Fatal(err)
	}
}

func (p Parameters) OutputCSVHeader() {
	_, err := fmt.Fprint(p.outputSimsFile, "ParmId,Run,TimeParm,TimeSim,It")
	if err != nil {
		log.Fatal(err)
	}
	for _, descriptor := range AgentStateNames {
		fmt.Fprintf(p.outputSimsFile, ",%s", string(descriptor.State))
	}
	_, err = fmt.Fprintf(p.outputSimsFile, "\n")
	if err != nil {
		log.Fatal(err)
	}
}

type Agent struct {
	id             int
	state          AgentState
	susceptibility float64
}

type Simulation struct {
	Created      string
	Run          int
	agents       []Agent
	iteration    int
	parameters   Parameters
	beforeEvents []EventType
	duringEvents []EventType
	afterEvents  []EventType
}

// Creates a new simulation
func NewSimulation(parameters Parameters) (*Simulation, error) {
	var simulation Simulation
	var beta distuv.Beta
	simulation.parameters = parameters
	beta.Alpha = parameters.S_E_contactsRiskAlpha.Value
	beta.Beta = parameters.S_E_contactsRiskBeta.Value
	simulation.Created = strconv.FormatInt(time.Now().UnixNano(), 16)

	eventStringToFunc := func(eventNames []string) ([]EventType, error) {
		result := make([]EventType, 0)
		for _, name := range eventNames {
			event, ok := EventMap[name]
			if !ok {
				return nil, fmt.Errorf("Unknown event %s", name)
			}
			result = append(result, event)
		}
		return result, nil
	}

	events, err := eventStringToFunc(parameters.BeforeEvents)
	if err != nil {
		return nil, err
	}
	simulation.beforeEvents = events

	events, err = eventStringToFunc(parameters.DuringEvents)
	if err != nil {
		return nil, err
	}
	simulation.duringEvents = events

	events, err = eventStringToFunc(parameters.AfterEvents)
	if err != nil {
		return nil, err
	}
	simulation.afterEvents = events

	setSusceptibility := func() float64 {
		switch parameters.ExposureEventMethod {
		case Beta:
			{
				return beta.Rand()
			}
		case Uniform:
			{
				return parameters.S_E_contactRiskUniform.Value
			}
		}
		return 0.0
	}

	// Create agents
	for i := range parameters.NumAgents {
		agent := Agent{
			id:             i,
			state:          'S',
			susceptibility: setSusceptibility(),
		}
		simulation.agents = append(simulation.agents, agent)
	}
	switch parameters.InitialPopulationExposureMethod {
	case Prob:
		{
			setInitialExposuresProb(simulation.agents,
				parameters.InitialExposureProb)
		}
	case Absolute:
		{
			setInitialExposuresAbsolute(simulation.agents,
				parameters.InitialExposures)
		}
	}
	return &simulation, nil
}

func randomisedLivingIndices(agents []Agent) []int {
	result := make([]int, 0)
	for i := range len(agents) {
		if agents[i].state != 'D' {
			result = append(result, i)
		}
	}
	rand.Shuffle(len(result), func(i, j int) {
		result[i], result[j] = result[j], result[i]
	})
	return result
}

func expose(a *Agent, b *Agent) {
	if a.state == 'S' && b.state == 'I' {
		if rand.Float64() < a.susceptibility {
			a.state = 'E'
		}
	} else if a.state == 'I' && b.state == 'S' {
		if rand.Float64() < b.susceptibility {
			b.state = 'E'
		}
	}
}

func (s *Simulation) exposeTransition(contacts int) {
	indices := randomisedLivingIndices(s.agents)
	if len(indices) < 2 {
		return
	}
	contacts = min(contacts, len(indices))
	for range contacts {
		i := rand.Intn(len(indices))
		j := rand.Intn(len(indices))
		a := &s.agents[indices[i]]
		b := &s.agents[indices[j]]
		expose(a, b)
	}
}

func (s *Simulation) transition(from AgentState, to AgentState, prob float64) {
	for i := range len(s.agents) {
		if s.agents[i].state == from {
			if rand.Float64() < prob {
				s.agents[i].state = to
			}
		}
	}
}

func (s *Simulation) EventTransitions() {
	for _, transition := range s.parameters.Transitions {
		switch transition.Method {
		case Standard:
			s.transition(transition.From, transition.To, transition.Prob[0].Value)
		case Exposure:
			s.exposeTransition(int(transition.Prob[0].Value))
		}
	}
}

func (s *Simulation) CountStates() map[AgentState]int {
	result := make(map[AgentState]int)
	for _, descriptor := range AgentStateNames {
		result[descriptor.State] = 0
	}
	for _, a := range s.agents {
		result[a.state]++
	}
	return result
}

var mu sync.Mutex

func (s *Simulation) EventReportStats() {
	output := fmt.Sprintf("%d,%d,%s,%s,%d", s.parameters.ParmId, s.Run, s.parameters.Created, s.Created, s.iteration)
	counts := s.CountStates()
	for _, descriptor := range AgentStateNames {
		output += fmt.Sprintf(",%d", counts[descriptor.State])
	}
	output += "\n"
	mu.Lock()
	defer mu.Unlock()
	_, err := s.parameters.outputSimsFile.WriteString(output)
	if err != nil {
		log.Fatal(err)
	}
}

func (s *Simulation) EventReportByIteration() {
	if s.iteration%s.parameters.ReportEvery == 0 {
		s.EventReportStats()
	}
}

type EventEntry struct {
	name  string
	event EventType
}

var EventList = []EventEntry{
	{"transitions", (*Simulation).EventTransitions},
	{"reportStats", (*Simulation).EventReportStats},
	{"reportStatsByIteration", (*Simulation).EventReportByIteration},
}

var EventMap map[string]EventType = func() map[string]EventType {
	result := make(map[string]EventType)

	for _, entry := range EventList {
		result[entry.name] = entry.event
	}
	return result
}()

func (s *Simulation) SimulateOnce() {
	iterations := s.iteration + s.parameters.Iterations

	for _, event := range s.beforeEvents {
		event(s)
	}
	s.iteration++
	for ; s.iteration <= iterations; s.iteration++ {
		for _, event := range s.duringEvents {
			event(s)
		}
	}
	for _, event := range s.afterEvents {
		event(s)
	}
}

func SimulateRuns(p Parameters) {
	var wg sync.WaitGroup
	for i := range p.Runs {
		wg.Add(1)
		go func(runIndex int) {
			defer wg.Done()
			s, err := NewSimulation(p)
			if err != nil {
				log.Fatal(err)
				return
			}
			s.Run = runIndex
			s.SimulateOnce()
		}(i)
	}
	wg.Wait()
}

func Simulate(p *Parameters) {
	parmsFile, err := os.Create(p.ParmsOutputFilename)
	if err != nil {
		log.Fatal(err)
	}
	p.outputParmsFile = parmsFile
	defer p.outputParmsFile.Close()

	simsFile, err := os.Create(p.SimsOutputFilename)
	if err != nil {
		log.Fatal(err)
	}
	p.outputSimsFile = simsFile
	defer p.outputSimsFile.Close()

	p.OutputCSVHeader()
	for i := range p.Simulations {
		p.ParmId = i
		switch p.ExposureEventMethod {
		case Uniform:
			p.S_E_contactRiskUniform.Perturb(i)
		case Beta:
			p.S_E_contactsRiskAlpha.Perturb(i)
			p.S_E_contactsRiskBeta.Perturb(i)
		}
		for _, transition := range p.Transitions {
			for _, prob := range transition.Prob {
				prob.Perturb(i)
			}
		}
		p.Output()
		SimulateRuns(*p)
	}
}

func main() {
	p := NewParameters()
	Simulate(&p)
}
