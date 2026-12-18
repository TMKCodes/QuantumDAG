// genesisminer asks for the content of a genesis block, mines it with HoohashV2, and prints the
// block as Go declarations ready to paste into domain/dagconfig/genesis.go.
//
// It asks for:
//   - the coinbase message: text, or raw bytes as hex:<hex>
//   - the timestamp in milliseconds (default: now)
//   - the difficulty bits (default: 0x1e7fffff, mainnet's)
//   - the subsidy recorded in the payload, in sompi (default: 100000000)
//   - the variable prefix ("" gives genesisBlock, "testnet" gives testnetGenesisBlock, ...)
//
// Answers are read line by line from stdin, so they can be piped in. Consensus does not check
// genesis's proof of work, but a mined genesis keeps the header honest for tools that do.
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
	"github.com/jessevdk/go-flags"
)

type config struct {
	Threads    int    `short:"t" long:"threads" description:"Mining goroutines (default: number of CPUs)"`
	StartNonce uint64 `long:"start-nonce" default:"0" description:"First nonce to try"`
	Out        string `short:"o" long:"out" description:"Also write the generated Go code to this file"`
}

const (
	defaultBits    = 0x1e7fffff
	defaultSubsidy = 100_000_000
)

func main() {
	cfg := &config{}
	if _, err := flags.Parse(cfg); err != nil {
		os.Exit(1)
	}
	if cfg.Threads <= 0 {
		cfg.Threads = runtime.NumCPU()
	}
	if err := run(cfg, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "genesisminer: %v\n", err)
		os.Exit(1)
	}
}

func run(cfg *config, in io.Reader, out io.Writer) error {
	p := &prompter{in: bufio.NewReader(in), out: out}
	spec, err := askSpec(p)
	if err != nil {
		return err
	}

	block := buildGenesis(spec, 0)
	target := difficulty.CompactToBig(spec.Bits)
	expected := new(big.Int).Div(new(big.Int).Lsh(big.NewInt(1), 256), new(big.Int).Add(target, big.NewInt(1)))
	fmt.Fprintf(out, "\nMerkle root:  %s\n", block.Header.HashMerkleRoot())
	fmt.Fprintf(out, "Target:       %064x\n", target)
	fmt.Fprintf(out, "Expected:     ~%s hashes\n", expected)
	fmt.Fprintf(out, "Mining on %d threads from nonce %d (Ctrl-C to stop)...\n", cfg.Threads, cfg.StartNonce)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var hashes atomic.Uint64
	start := time.Now()
	done := make(chan struct{})
	go reportProgress(out, &hashes, start, done)
	result, err := mine(ctx, block.Header, cfg.StartNonce, cfg.Threads, &hashes)
	close(done)
	if err != nil {
		return err
	}
	elapsed := time.Since(start)

	block = buildGenesis(spec, result.Nonce)
	// Recheck the result the way the node computes it, from the finished header.
	if valid, _ := pow.NewState(block.Header.ToMutable()).CheckProofOfWork(block, true); !valid {
		return fmt.Errorf("nonce %d does not verify; this is a bug", result.Nonce)
	}

	fmt.Fprintf(out, "\nFound nonce %d after %d hashes in %s (%.0f H/s)\n",
		result.Nonce, hashes.Load(), elapsed.Round(time.Millisecond), float64(hashes.Load())/elapsed.Seconds())
	fmt.Fprintf(out, "PoW hash:     %s\n", result.PowHash)
	fmt.Fprintf(out, "Block hash:   %s\n\n", consensushashing.BlockHash(block))

	code := formatGo(spec, block)
	fmt.Fprint(out, code)
	if cfg.Out != "" {
		if err := os.WriteFile(cfg.Out, []byte(code), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(out, "\nWrote %s\n", cfg.Out)
	}
	return nil
}

func reportProgress(out io.Writer, hashes *atomic.Uint64, start time.Time, done <-chan struct{}) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			n := hashes.Load()
			fmt.Fprintf(out, "  %d hashes, %.0f H/s\n", n, float64(n)/time.Since(start).Seconds())
		}
	}
}

func askSpec(p *prompter) (*genesisSpec, error) {
	spec := &genesisSpec{}

	for {
		message, err := p.ask("Genesis message (text, or hex:<bytes>)", "")
		if err != nil {
			return nil, err
		}
		if message == "" {
			p.say("The message cannot be empty.")
			continue
		}
		if hexText, ok := strings.CutPrefix(message, "hex:"); ok {
			data, err := hex.DecodeString(strings.TrimSpace(hexText))
			if err != nil {
				p.say("Not valid hex: %v", err)
				continue
			}
			spec.ExtraData = data
		} else {
			spec.ExtraData = []byte(message)
			spec.ExtraDataText = message
		}
		break
	}

	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	for {
		answer, err := p.ask("Timestamp in milliseconds since the epoch", now)
		if err != nil {
			return nil, err
		}
		ms, err := strconv.ParseInt(answer, 10, 64)
		if err != nil || ms < 0 {
			p.say("Give a non-negative integer.")
			continue
		}
		spec.TimeInMillis = ms
		p.say("  = %s", time.UnixMilli(ms).UTC().Format(time.RFC3339Nano))
		break
	}

	for {
		answer, err := p.ask("Difficulty bits (hex 0x... or decimal)", fmt.Sprintf("0x%08x", defaultBits))
		if err != nil {
			return nil, err
		}
		bits, err := strconv.ParseUint(answer, 0, 32)
		if err != nil {
			p.say("Give a 32-bit number.")
			continue
		}
		if difficulty.CompactToBig(uint32(bits)).Sign() <= 0 {
			p.say("Those bits give a target of zero or below; nothing can meet it.")
			continue
		}
		spec.Bits = uint32(bits)
		break
	}

	for {
		answer, err := p.ask("Subsidy recorded in the coinbase payload, in sompi", strconv.Itoa(defaultSubsidy))
		if err != nil {
			return nil, err
		}
		subsidy, err := strconv.ParseUint(answer, 10, 64)
		if err != nil {
			p.say("Give a non-negative integer.")
			continue
		}
		spec.Subsidy = subsidy
		break
	}

	prefix, err := p.ask("Go variable prefix (empty for genesisBlock, e.g. testnet for testnetGenesisBlock)", "")
	if err != nil {
		return nil, err
	}
	spec.VarPrefix = prefix
	return spec, nil
}

type prompter struct {
	in  *bufio.Reader
	out io.Writer
}

// ask prints question and returns the trimmed answer, or def for an empty one. At end of input it
// returns the last partial answer, or an error if there is none.
func (p *prompter) ask(question, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(p.out, "%s [%s]: ", question, def)
	} else {
		fmt.Fprintf(p.out, "%s: ", question)
	}
	line, err := p.in.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		if err == io.EOF {
			if def != "" {
				fmt.Fprintln(p.out)
				return def, nil
			}
			return "", fmt.Errorf("input ended before %q was answered", question)
		}
		return "", err
	}
	answer := strings.TrimSpace(line)
	if answer == "" {
		return def, nil
	}
	return answer, nil
}

func (p *prompter) say(format string, args ...any) {
	fmt.Fprintf(p.out, format+"\n", args...)
}
