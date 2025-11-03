package main

import (
	"bytes"
	"fmt"
	"math/rand"

	"github.com/davecgh/go-spew/spew"
)

// The higher level representation: corresponds directly to the query that the
// user submitted.

type Rel interface {
	Format(buf *bytes.Buffer)
}

type Scalar interface {
	Format(buf *bytes.Buffer)
}

type ColumnName struct {
	Name string
}

func (c *ColumnName) Format(buf *bytes.Buffer) {
	buf.WriteString(c.Name)
}

type Table struct {
	Name string
}

func (t *Table) Format(buf *bytes.Buffer) {
	buf.WriteString(t.Name)
}

type Select struct {
	From  Rel
	Where Scalar
}

func (s *Select) Format(buf *bytes.Buffer) {
	buf.WriteString("(SELECT * FROM ")
	s.From.Format(buf)
	buf.WriteString(" WHERE ")
	s.Where.Format(buf)
	buf.WriteString(")")
}

type Join struct {
	Lhs Rel
	Rhs Rel
	On  Scalar
}

func (j *Join) Format(buf *bytes.Buffer) {
	buf.WriteString("(")
	j.Lhs.Format(buf)
	buf.WriteString(" INNER JOIN ")
	j.Rhs.Format(buf)
	buf.WriteString(" ON ")
	j.On.Format(buf)
	buf.WriteString(")")
}

// The lower level representation: the plan.

type ColumnId int
type TableId int

type ScalarExpr interface {
}

type ColRef struct {
	Id ColumnId
}

type Eq struct {
	Lhs Scalar
	Rhs Scalar
}

func (e *Eq) Format(buf *bytes.Buffer) {
	buf.WriteString("(")
	e.Lhs.Format(buf)
	buf.WriteString(" = ")
	e.Rhs.Format(buf)
	buf.WriteString(")")
}

type Plan interface {
}

type Scan struct {
	Id TableId
}

type Filter struct {
	Input     Plan
	Predicate ScalarExpr
}

//

type ColInfo struct {
	Name string
	Id   ColumnId
}

type Scope struct {
	parent *Scope
	cols   []ColInfo
}

// Child is used when we need to add columns to a scope but not overwrite
// existing columns. This is mostly needed for correlated subqueries.
func (s *Scope) Child() *Scope {
	return &Scope{
		parent: s,
	}
}

// Add adds a new column to a scope
func (s *Scope) Add(colName string) {
	s.cols = append(s.cols, ColInfo{colName, ColumnId(len(s.cols) + 1)})
}

// Push adds a new column to a scope.
func (s *Scope) Push(colName string, id ColumnId) {
	s.cols = append(s.cols, ColInfo{colName, id})
}

// Find looks for a column in the scope with the given name.
func (s *Scope) Find(colName string) (ColumnId, error) {
	for _, col := range s.cols {
		if col.Name == colName {
			return col.Id, nil
		}
	}
	if s.parent != nil {
		return s.parent.Find(colName)
	}
	return 0, fmt.Errorf("no column named %q in scope", colName)
}

type TableMeta struct {
	Name string
	Id   TableId
	Cols []string
}

type Schema struct {
	Tables []TableMeta
}

func (s *Schema) Get(tableName string) (TableMeta, error) {
	for _, t := range s.Tables {
		if t.Name == tableName {
			return t, nil
		}
	}
	return TableMeta{}, fmt.Errorf("no table in database named %q", tableName)
}

func (l *Lowerer) LowerScalar(s Scalar, scope *Scope) (ScalarExpr, error) {
	switch s := s.(type) {
	case *ColumnName:
		col, err := scope.Find(s.Name)
		if err != nil {
			return nil, err
		}

		return ColRef{col}, nil
	default:
		panic(fmt.Sprintf("unhandled: %T", s))
	}
}

// Lower builds a relational expression and adds its columns to `scope`.
func (l *Lowerer) Lower(r Rel, schema Schema, scope *Scope) (Plan, error) {
	switch r := r.(type) {
	case *Select:
		input, err := l.Lower(r.From, schema, scope)
		if err != nil {
			return nil, err
		}

		// Now build the predicate.
		predicate, err := l.LowerScalar(r.Where, scope)
		if err != nil {
			return nil, err
		}

		return Filter{
			Input:     input,
			Predicate: predicate,
		}, nil
	case *Table:
		// First, look up the table in the schema:
		table, err := schema.Get(r.Name)
		if err != nil {
			return nil, err
		}

		// Now add all of its columns to the scope.
		for _, col := range table.Cols {
			id := l.AddCol(col)
			scope.Push(col, id)
		}

		return Scan{Id: table.Id}, nil
	default:
		panic(fmt.Sprintf("unhandled: %T", r))
	}

	return nil, nil
}

type Lowerer struct {
	Cols []string
}

func (l *Lowerer) AddCol(name string) ColumnId {
	l.Cols = append(l.Cols, name)
	return ColumnId(len(l.Cols) - 1)
}

func main() {
	if err := run(); err != nil {
		panic(err)
	}
}

type Gen struct {
	schema Schema
}

func (g *Gen) Column(scope *Scope) Scalar {
	// This should use reservoir sampling
	var allCols []ColInfo
	for scope != nil {
		allCols = append(allCols, scope.cols...)
		scope = scope.parent
	}
	idx := rand.Intn(len(allCols))
	return &ColumnName{allCols[idx].Name}
}

// Scalar generates a scalar expression for the given scope.
func (g *Gen) Scalar(scope *Scope) Scalar {
	if rand.Intn(2) == 0 {
		// Bare column reference.
		return g.Column(scope)
	} else {
		// Equality.
		return &Eq{
			Lhs: g.Column(scope),
			Rhs: g.Column(scope),
		}
	}
}

// Table returns a random table in the schema and adds its columns to the
// scope.
func (g *Gen) Table(scope *Scope) Rel {
	idx := rand.Intn(len(g.schema.Tables))
	for _, col := range g.schema.Tables[idx].Cols {
		scope.Add(col)
	}
	return &Table{g.schema.Tables[idx].Name}
}

func (g *Gen) Rel(scope *Scope) Rel {
	v := rand.Intn(4)
	if v < 2 {
		return g.Table(scope)
	} else if v < 3 {
		return &Select{
			From:  g.Rel(scope),
			Where: g.Scalar(scope),
		}
	} else if v < 4 {
		return &Join{
			Lhs: g.Rel(scope),
			Rhs: g.Rel(scope),
			On:  g.Scalar(scope),
		}
	}
	return nil
}

func run() error {
	schema := Schema{
		Tables: []TableMeta{
			{"abc", 1, []string{"a", "b", "c"}},
			{"def", 2, []string{"d", "e", "f"}},
		},
	}

	query := &Select{
		From: &Select{
			From:  &Table{"abc"},
			Where: &ColumnName{"a"},
		},
		Where: &ColumnName{"b"},
	}

	lowerer := &Lowerer{}

	plan, err := lowerer.Lower(query, schema, &Scope{})
	if err != nil {
		return err
	}

	spew.Dump(plan)

	for range 10 {
		g := &Gen{schema: schema}
		fake := g.Rel(&Scope{})
		// spew.Dump(fake)
		var out bytes.Buffer
		fake.Format(&out)
		fmt.Println(out.String())
	}

	return nil
}
