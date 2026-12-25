package policy

// budgetNeeds adds what the budget check reads, when the key has a budget.
func budgetNeeds(r *Request, n *Needs) {
	if r.Key.BudgetMonthlyUSD == nil {
		return
	}
	n.Droplets, n.Volumes, n.Prices = true, true, true
	if r.Key.Kubernetes != nil {
		n.Clusters = true
	}
}

// workerNeeds adds the cluster listing when Droplets have to be told apart
// from Kubernetes worker nodes.
func workerNeeds(r *Request, n *Needs) {
	if r.Key.Kubernetes != nil {
		n.Clusters = true
	}
}

// workers returns the IDs of Droplets that are Kubernetes worker nodes.
func workers(r *Request, st *State) map[string]bool {
	ids := map[string]bool{}
	if r.Key.Kubernetes == nil {
		return ids
	}
	for _, c := range st.Clusters {
		for _, p := range c.Pools {
			for _, id := range p.DropletIDs {
				ids[id] = true
			}
		}
	}
	return ids
}

// countedDroplets returns the Droplets that count against Droplet limits.
func countedDroplets(r *Request, st *State) []Droplet {
	skip := workers(r, st)
	if len(skip) == 0 {
		return st.Droplets
	}
	var out []Droplet
	for _, d := range st.Droplets {
		if !skip[d.ID] {
			out = append(out, d)
		}
	}
	return out
}

func price(st *State, size string) (float64, *Rejection) {
	p, ok := st.Prices[size]
	if !ok {
		return 0, invalid("size %q is not in the price list, so the budget can't be checked", size)
	}
	return p, nil
}

// maxPrice returns the price of the most expensive of sizes.
func maxPrice(st *State, sizes []string) (float64, *Rejection) {
	best := 0.0
	for _, s := range sizes {
		p, rej := price(st, s)
		if rej != nil {
			return 0, rej
		}
		if p > best {
			best = p
		}
	}
	return best, nil
}

func maxInt(values []int) int {
	best := 0
	for _, v := range values {
		if v > best {
			best = v
		}
	}
	return best
}

// runRate estimates the team's monthly cost for what the budget covers.
func runRate(r *Request, st *State) (float64, *Rejection) {
	total := 0.0
	for _, d := range countedDroplets(r, st) {
		p, rej := maxPrice(st, d.Sizes)
		if rej != nil {
			return 0, rej
		}
		total += p
	}
	for _, v := range st.Volumes {
		total += float64(maxInt(v.GBs)) * r.Config.VolumePrice
	}
	if r.Key.Kubernetes != nil {
		for _, c := range st.Clusters {
			for _, p := range c.Pools {
				unit, rej := price(st, p.Size)
				if rej != nil {
					return 0, rej
				}
				total += unit * float64(p.Nodes)
			}
		}
	}
	return total, nil
}

// budgetCheck rejects a change that adds cost and takes the run rate over the
// key's budget. A change that adds nothing is never rejected.
func budgetCheck(r *Request, st *State, added func() (float64, *Rejection)) *Rejection {
	if r.Key.BudgetMonthlyUSD == nil {
		return nil
	}
	extra, rej := added()
	if rej != nil {
		return rej
	}
	if extra <= 0 {
		return nil
	}
	rate, rej := runRate(r, st)
	if rej != nil {
		return rej
	}
	if rate+extra > *r.Key.BudgetMonthlyUSD+1e-6 {
		return invalid("budget: the run rate would be $%.2f a month and the budget is $%.2f", rate+extra, *r.Key.BudgetMonthlyUSD)
	}
	return nil
}
