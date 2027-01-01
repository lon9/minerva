// Command loadtest-seed/s3put drives PUT (then GET) load against the
// SeaweedFS S3 gateway to find where the S3 gateway / filer saturate
// (docs/architecture/scalability-design.md section 4.5). It uses a static access key from
// the dev seaweedfs.env (S3_ACCESS_KEY / S3_SECRET_KEY) and needs a
// port-forward to svc/seaweedfs-s3 (-endpoint, default http://localhost:8333).
//
// Usage:
//
//	S3_ACCESS_KEY=... S3_SECRET_KEY=... go run ./scripts/loadtest-seed/s3put \
//	  [-concurrency=8] [-objects=2000] [-size=65536] [-bucket=loadtest-s3put] [-get] [-put=false]
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func main() {
	endpoint := flag.String("endpoint", "http://localhost:8333", "S3 gateway URL")
	bucket := flag.String("bucket", "loadtest-s3put", "bucket (created if missing)")
	conc := flag.Int("concurrency", 8, "parallel workers")
	n := flag.Int("objects", 2000, "objects to PUT")
	size := flag.Int("size", 64*1024, "object size in bytes")
	get := flag.Bool("get", false, "also GET every object back")
	put := flag.Bool("put", true, "PUT the objects; false reads existing ones only (use -get with a prefix another gateway wrote, to check two filers share metadata)")
	prefix := flag.String("prefix", fmt.Sprintf("run-%d/", time.Now().Unix()), "key prefix")
	connect := flag.String("connect", "", "host:port to dial instead of the endpoint's host (keeps the endpoint Host header for SigV4 and Traefik host routing)")
	flag.Parse()

	httpClient := &http.Client{}
	if *connect != "" {
		dialer := &net.Dialer{}
		httpClient.Transport = &http.Transport{
			MaxIdleConnsPerHost: 256,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, *connect)
			},
		}
	}

	client := s3.New(s3.Options{
		HTTPClient:   httpClient,
		BaseEndpoint: aws.String(*endpoint),
		Region:       "us-east-1",
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(os.Getenv("S3_ACCESS_KEY"), os.Getenv("S3_SECRET_KEY"), ""),
	})
	ctx := context.Background()
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: bucket}); err != nil {
		fmt.Fprintln(os.Stderr, "create bucket (ignored if it exists):", err)
	}
	body := bytes.Repeat([]byte("x"), *size)

	run := func(name string, op func(key string) error) {
		keys := make(chan string)
		var mu sync.Mutex
		var lat []time.Duration
		errs := 0
		var wg sync.WaitGroup
		start := time.Now()
		for i := 0; i < *conc; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := range keys {
					t := time.Now()
					err := op(k)
					d := time.Since(t)
					mu.Lock()
					if err != nil {
						errs++
						if errs <= 3 {
							fmt.Fprintln(os.Stderr, name, "error:", err)
						}
					} else {
						lat = append(lat, d)
					}
					mu.Unlock()
				}
			}()
		}
		for i := 0; i < *n; i++ {
			keys <- fmt.Sprintf("%sobj-%06d", *prefix, i)
		}
		close(keys)
		wg.Wait()
		el := time.Since(start)
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		p := func(q float64) time.Duration {
			if len(lat) == 0 {
				return 0
			}
			return lat[int(float64(len(lat)-1)*q)]
		}
		fmt.Printf("%s: ok=%d err=%d elapsed=%.1fs %.0f req/s %.1f MiB/s p50=%v p95=%v p99=%v\n",
			name, len(lat), errs, el.Seconds(), float64(len(lat))/el.Seconds(),
			float64(len(lat)**size)/el.Seconds()/(1<<20), p(.5), p(.95), p(.99))
	}

	if *put {
		run("PUT", func(k string) error {
			_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: aws.String(k), Body: bytes.NewReader(body)})
			return err
		})
	}
	if *get {
		run("GET", func(k string) error {
			o, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: aws.String(k)})
			if err != nil {
				return err
			}
			defer o.Body.Close()
			_, err = io.Copy(io.Discard, o.Body)
			return err
		})
	}
}
